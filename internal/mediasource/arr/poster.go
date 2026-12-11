package arr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// maxPosterBytes bounds one poster; a larger one is refused, never cut.
const maxPosterBytes = 2 << 20

// posterBudget bounds a Fetch whose context has no deadline, as arrapi's
// WithTimeout bounds the adapters' undeadlined reads.
const posterBudget = 30 * time.Second

// maxPosterHops caps the redirects of one fetch across both legs, httpclient's
// default.
const maxPosterHops = 5

var (
	errPosterTooLarge = errtext.Errorf("poster exceeds %d bytes", maxPosterBytes)
	errPosterHops     = errtext.Errorf("poster redirects more than %d times", maxPosterHops)
	errPosterKeyEcho  = errtext.New("poster redirect refused: its address carries the credential")
)

// Poster fetches a cover across two trust zones. The credentialed leg
// follows only same-origin redirects; its first cross-origin redirect is
// refetched with no header through the public leg, which reaches only
// public https addresses, never one whose address carries the key, and
// never returns to the credentialed one.
type Poster struct{ arr, public *http.Client }

// publicOptions extend the public leg's ssrf transport; tests add a resolver.
var publicOptions []ssrf.TransportOption

// NewPoster builds both legs, each sending through proxy, nil meaning
// direct: the credentialed one a copy of arr, whose transport proxy does
// not reach, or with a nil arr an httpclient client sending through proxy,
// and the public one over ssrf's transport with the same Timeout. The
// public leg names no fixed host, so through a proxy too it reaches only a
// checked public address.
func NewPoster(arr *http.Client, proxy func(*http.Request) (*url.URL, error)) *Poster {
	c := httpclient.New(0, httpclient.WithProxy(proxy))
	if arr != nil {
		*c = *arr
	}
	public := ssrf.SafeTransport(append(slices.Clone(publicOptions), ssrf.WithProxy(proxy))...)
	return &Poster{arr: c, public: &http.Client{Transport: public, Timeout: c.Timeout}}
}

// Fetch reads the whole cover at rawURL, sending apiKey only to its origin,
// before returning it with its content type, both legs inside ctx's deadline
// or, when it has none, 30 s. A 404 answers false; a body over
// maxPosterBytes is Protocol.
func (p *Poster) Fetch(ctx context.Context, rawURL, apiKey string) (body io.ReadCloser, contentType string, found bool, err error) {
	ctx, cancel := httpclient.ContextWithDefaultTimeout(ctx, posterBudget)
	defer cancel()
	hops := 0
	sameOrigin := httpclient.RedirectPolicy(httpclient.WithSameOrigin(true), httpclient.WithMaxHops(maxPosterHops))
	arr := *p.arr
	arr.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		var refused *httpclient.RedirectRefusedError
		verdict := sameOrigin(req, via)
		if errors.As(verdict, &refused) && refused.Reason != httpclient.RedirectTooMany {
			return http.ErrUseLastResponse
		}
		if verdict == nil {
			hops = len(via)
		}
		return verdict
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, "", false, sourceError(mediasource.Protocol, errtext.New("poster URL is not a valid URL"))
	}
	req.Header.Set("X-Api-Key", apiKey)
	resp, err := arr.Do(req) // #nosec G704 -- rawURL is the configured arr origin's; CheckRedirect stops before any other origin
	if err != nil {
		return nil, "", false, arrLegError(err, apiKey)
	}
	defer drain(resp)
	if !isRedirect(resp.StatusCode) {
		return readPoster(resp)
	}
	var public *http.Response
	if public, err = p.refetchPublic(ctx, resp, hops+1, apiKey); err != nil {
		return nil, "", false, err
	}
	defer drain(public)
	return readPoster(public)
}

// arrLegError classifies the credentialed leg's err, apiKey redacted: its
// own hop cap a loop, as arrapi's is, and anything else as Classify does.
func arrLegError(err error, apiKey string) *mediasource.SourceError {
	redacted := httpclient.RedactTransportError(err, "poster", httpclient.Secret(apiKey))
	if refused, ok := errors.AsType[*httpclient.RedirectRefusedError](err); ok && refused.Reason == httpclient.RedirectTooMany {
		return sourceError(mediasource.Protocol, errtext.Wrap(redacted, posterLoopWords))
	}
	return Classify(redacted)
}

// posterLoopWords names the loop whatever redacted holds: a redacted
// message keeps no chain to read the refusal from.
func posterLoopWords(error) (errtext.Said, bool) { return redirectWords(true), true }

// refetchPublic refetches a credentialed leg's cross-origin redirect through the
// public leg, with no header, counting hops already followed and refusing any
// hop whose address carries apiKey.
func (p *Poster) refetchPublic(ctx context.Context, redirect *http.Response, hops int, apiKey string) (*http.Response, error) {
	loc, err := redirect.Location()
	if err != nil {
		return nil, sourceError(mediasource.Protocol, errtext.New("poster redirect has no valid Location"))
	}
	if hops > maxPosterHops {
		return nil, sourceError(mediasource.Protocol, errPosterHops)
	}
	if carriesKey(loc, apiKey) {
		return nil, sourceError(mediasource.Protocol, errPosterKeyEcho)
	}
	if err = ssrf.ValidateURL(loc.String()); err != nil {
		return nil, sourceError(mediasource.Protocol, errtext.Errorf("poster redirect refused: %w", err))
	}
	public := *p.public
	safe := ssrf.SafeRedirectPolicy(nil)
	public.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if hops+len(via) > maxPosterHops {
			return errPosterHops
		}
		if carriesKey(req.URL, apiKey) {
			return errPosterKeyEcho
		}
		return safe(req, via)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), http.NoBody)
	if err != nil {
		return nil, sourceError(mediasource.Protocol, errtext.New("poster redirect has no valid Location"))
	}
	resp, err := public.Do(req) // #nosec G704 -- loc passed ssrf.ValidateURL and the public leg dials through ssrf.SafeTransport
	var serr *ssrf.Error
	switch {
	case errors.Is(err, errPosterHops):
		return nil, sourceError(mediasource.Protocol, errPosterHops)
	case errors.Is(err, errPosterKeyEcho):
		return nil, sourceError(mediasource.Protocol, errPosterKeyEcho)
	case errors.As(err, &serr) && serr.Kind == ssrf.KindDNSFailed:
		return nil, sourceError(mediasource.Unreachable, errtext.Errorf("the poster redirect's host did not resolve: %w", serr))
	case errors.As(err, &serr):
		return nil, sourceError(mediasource.Protocol, errtext.Errorf("poster redirect refused: %w", serr))
	case err != nil:
		return nil, Classify(httpclient.LogSafeError(err))
	}
	return resp, nil
}

// carriesKey reports whether u's userinfo, path, query or fragment holds key,
// as sent or percent-decoded, or its host does in any case, as DNS reads it.
func carriesKey(u *url.URL, key string) bool {
	if key == "" {
		return false
	}
	raw := u.EscapedPath() + "?" + u.RawQuery + "#" + u.EscapedFragment()
	if u.User != nil {
		raw += "@" + u.User.String()
	}
	return strings.Contains(raw, key) || strings.Contains(percentDecode(raw), key) ||
		strings.Contains(strings.ToLower(u.Host), strings.ToLower(key))
}

// percentDecode decodes each well-formed %XX in s and keeps everything else,
// so one malformed escape cannot hide the rest.
func percentDecode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// readPoster reads resp's whole cover; the caller drains and closes resp.
func readPoster(resp *http.Response) (body io.ReadCloser, contentType string, found bool, err error) {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, "", false, nil
	case resp.StatusCode != http.StatusOK:
		return nil, "", false, sourceError(statusCause(resp.StatusCode), errtext.Errorf("the poster request answered HTTP %d", resp.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPosterBytes+1))
	switch {
	case err != nil:
		return nil, "", false, sourceError(mediasource.Unreachable, errtext.Errorf("could not read the poster: %w", httpclient.LogSafeError(err)))
	case len(b) > maxPosterBytes:
		return nil, "", false, sourceError(mediasource.Protocol, errPosterTooLarge)
	}
	return io.NopCloser(bytes.NewReader(b)), resp.Header.Get("Content-Type"), true, nil
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxPosterBytes))
	_ = resp.Body.Close()
}
