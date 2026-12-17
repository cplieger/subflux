package provider

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider/internal/dialhook"
)

const (
	// fetchAttempts and fetchBaseDelay are the GET and HEAD retry budget.
	fetchAttempts  = 3
	fetchBaseDelay = 2 * time.Second

	// httpClientTimeout is above the longest deadline a caller of
	// HTTPClient sets (the anime map refresh's 2 minutes), so a call under a
	// context with none still ends.
	httpClientTimeout = 3 * time.Minute

	// exceptionRequests caps the requests one Search, Fetch or Test of an
	// Exception entry puts on the wire, robots.txt GETs, redirect hops and
	// retries included; exceptionPause is the least back-off its 403, 429
	// or 503 gets.
	exceptionRequests = 4
	exceptionPause    = time.Hour
)

// userAgent is what every entry but an Exception with its own UserAgent
// sends.
func userAgent() string {
	return "subflux/" + buildinfo.Version() + " (+https://github.com/cplieger/subflux)"
}

// Client is the only HTTP path an adapter has. Build makes it from the
// entry's Hosts.
type Client struct {
	rt           *pinned
	quirk        func(*http.Response, []byte) error
	credentialed bool
	exception    bool
}

// pinned is the Client's round tripper, which http.Client runs on every
// redirect hop: it refuses a request to a host outside hosts before dialing,
// drops Referer on every hop, refuses a credential on a hop to another host,
// sets the entry's User-Agent, and for an Exception entry holds each call to
// its request cap and each host to its robots.txt, read under credential
// from robots. Every request it admits, each redirect hop and retry a round
// trip of its own, counts toward the cap of a call not Detached.
type pinned struct {
	base       *http.Transport
	robots     *Robots
	id         ProviderID
	ua         string
	hosts      []string
	secrets    []string
	credential [32]byte
	exception  bool
}

func newClient(e *Entry, credentialed bool, robots *Robots, credential [32]byte, secrets []string, proxy func(*http.Request) (*url.URL, error)) Client {
	if proxy == nil {
		proxy = direct
	}
	// The entry's Hosts are constants, which WithFixedHosts requires. Under
	// WithProxy, direct answers included, ssrf runs every TLS dial, so the
	// test hook in front of it sees both the direct and the proxied path.
	t := ssrf.SafeTransport(ssrf.WithProxy(proxy), ssrf.WithFixedHosts(e.Hosts...))
	dialTLS := t.DialTLSContext
	t.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if d := dialhook.From(ctx); d != nil {
			return d(ctx, network, addr)
		}
		return dialTLS(ctx, network, addr)
	}
	return Client{
		rt: &pinned{
			base: t, hosts: slices.Clone(e.Hosts), secrets: secrets, ua: cmp.Or(e.UserAgent, userAgent()),
			exception: e.Exception, robots: robots, id: e.ID, credential: credential,
		},
		quirk:        e.Quirk,
		credentialed: credentialed,
		exception:    e.Exception,
	}
}

func direct(*http.Request) (*url.URL, error) { return nil, nil }

func (p *pinned) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if req.URL.Scheme != "https" || !slices.Contains(p.hosts, host) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, &Failure{Kind: Permanent, Msg: errtext.Say("the request's host is not one of the provider's hosts")}
	}
	from := origin(req)
	ctx := req.Context()
	req = req.Clone(ctx)
	// The entry's User-Agent replaces the request's after the check, so a
	// Secret only the replaced one spells refuses no hop. A hop drops
	// Referer, since the URL it comes from can hold a key (ssrf's redirect
	// policy drops it too; this covers a caller whose CheckRedirect keeps it).
	dropHeader(req.Header, "User-Agent")
	if req.Response != nil {
		dropHeader(req.Header, "Referer")
	}
	if from != host {
		if err := p.leave(req, from); err != nil {
			return nil, err
		}
	}
	req.Header.Set("User-Agent", p.ua)
	sent, _ := ctx.Value(sentKey{}).(*atomic.Int64)
	switch {
	case p.exception:
		if err := p.admitException(req, sent); err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, err
		}
	case sent != nil:
		sent.Add(1)
	}
	return p.base.RoundTrip(req)
}

// leave refuses req, a hop from the chain's first host from to another,
// when it carries a credential.
func (p *pinned) leave(req *http.Request, from string) error {
	if !p.carriesCredential(req) {
		return nil
	}
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return &Failure{Kind: Transient, final: true, Host: from, Msg: errtext.Say("a credentialed request was redirected to another host")}
}

// origin is the host of the request that began req's redirect chain.
func origin(req *http.Request) string {
	for req.Response != nil && req.Response.Request != nil {
		req = req.Response.Request
	}
	return req.URL.Hostname()
}

// carriesCredential reports whether req sends a body, an Authorization or
// Cookie header under any letter case, a part the check does not read (an
// opaque target, a Host of its own, trailers), or one of the entry's Secret
// values in a header value, the path or the query, as sent or as a recipient
// reads it after one or two decoding passes (views). It reads req before the
// entry's User-Agent is set and before net/http adds what it sends unasked
// (the "/" of an empty path, Accept-Encoding). A Secret in an encoding of the
// adapter's own, base64 and the like, is beyond any such check.
func (p *pinned) carriesCredential(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody || req.URL.Opaque != "" || req.Host != "" && req.Host != req.URL.Host || len(req.Trailer) > 0 {
		return true
	}
	if hasHeader(req.Header, "Authorization") || hasHeader(req.Header, "Cookie") {
		return true
	}
	return len(p.secrets) > 0 && p.secretIn(req)
}

// secretIn reports whether one of the entry's Secret values is in a view of
// req's path (percent decoding only, as a path is read: its '+' stays a '+'),
// its query or a header value.
func (p *pinned) secretIn(req *http.Request) bool {
	if p.spelled(req.URL.EscapedPath(), false) || p.spelled(req.URL.RawQuery, true) {
		return true
	}
	for _, vs := range req.Header {
		for _, v := range vs {
			if p.spelled(v, true) {
				return true
			}
		}
	}
	return false
}

func (p *pinned) spelled(v string, form bool) bool {
	return slices.ContainsFunc(views(v, form), func(seen string) bool {
		return slices.ContainsFunc(p.secrets, func(s string) bool { return s != "" && strings.Contains(seen, s) })
	})
}

// views is v as sent and after one and two decoding passes, each pass
// percent-only or, when form, also form decoding ('+' read as a space): the
// readings a recipient that decodes up to twice may make. Form then form is
// left out: it reads as percent then form, since neither '+' nor ' ' is
// part of an escape.
func views(v string, form bool) []string {
	once := decoded(v, false)
	out := []string{v, once, decoded(once, false)}
	if form {
		formed := decoded(v, true)
		out = append(out, decoded(once, true), formed, decoded(formed, false))
	}
	return out
}

// hasHeader reports whether h holds a value under name in any letter case:
// Header.Values looks up only the canonical spelling.
func hasHeader(h http.Header, name string) bool {
	for k, vs := range h {
		if len(vs) > 0 && strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// dropHeader is Header.Del for name in any letter case.
func dropHeader(h http.Header, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}

// decoded is v with each valid %XX escape decoded and, when form, each '+'
// read as a space, as a form's query is. An invalid escape stays as it is, so
// it hides no other field, which a recipient decoding each field apart
// (url.ParseQuery) still reads.
func decoded(v string, form bool) string {
	var b strings.Builder
	b.Grow(len(v))
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '%' && i+2 < len(v) {
			if n, err := strconv.ParseUint(v[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		if c == '+' && form {
			c = ' '
		}
		b.WriteByte(c)
	}
	return b.String()
}

// admitException is the host's robots.txt, then the call's request cap,
// which the robots.txt GET may have spent; a robots.txt GET passes the cap
// only.
func (p *pinned) admitException(req *http.Request, sent *atomic.Int64) error {
	host := req.URL.Hostname()
	if req.Context().Value(robotsKey{}) == nil {
		if spent(sent) {
			return spentFailure(host)
		}
		if err := p.robotsGate(req); err != nil {
			return err
		}
	}
	if !reserve(sent) {
		return spentFailure(host)
	}
	return nil
}

var spentMsg = errtext.Say("the call already sent its 4 requests")

func spentFailure(host string) *Failure {
	return &Failure{Kind: Permanent, Host: host, Msg: spentMsg, spent: true}
}

// isSpent reports whether err is the cap's refusal of a request.
func isSpent(err error) bool {
	f, ok := errors.AsType[*Failure](err)
	return ok && f.spent
}

func spent(sent *atomic.Int64) bool {
	return sent != nil && sent.Load() >= exceptionRequests
}

// reserve counts one request against sent's cap, false when none is left;
// a nil sent, a Detached call's, has no cap.
func reserve(sent *atomic.Int64) bool {
	if sent == nil {
		return true
	}
	for {
		n := sent.Load()
		if n >= exceptionRequests {
			return false
		}
		if sent.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

// sentKey carries the wrapper's per-call request count, so a Skipped
// returned after a request is told from one returned before any.
type sentKey struct{}

// Detached is ctx for work a call starts but does not own, such as the
// anime map's shared refresh: never cancelled with ctx, and its requests are
// not the call's, so they neither count toward an Exception's cap nor turn
// the call's Skipped into a Failure.
func Detached(ctx context.Context) context.Context {
	return context.WithValue(context.WithoutCancel(ctx), sentKey{}, (*atomic.Int64)(nil))
}

func (c Client) httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: c.rt, Timeout: timeout, CheckRedirect: checkRedirect}
}

var safeRedirect = ssrf.SafeRedirectPolicy(nil)

// checkRedirect is ssrf's redirect policy, its refusal classed here, before
// any lookup: the hop limit, which a loop reaches, or an invalid host is what
// the chain answered, Transient but never sent again, and any other refusal
// is of the URL alone, Permanent.
func checkRedirect(req *http.Request, via []*http.Request) error {
	err := safeRedirect(req, via)
	e, ok := errors.AsType[*ssrf.Error](err)
	if !ok {
		return err
	}
	f := &Failure{Kind: Permanent, Host: via[0].URL.Hostname(), Msg: errtext.Say("%w", e)}
	if e.Kind == ssrf.KindTooManyRedirects || e.Kind == ssrf.KindInvalidHost {
		f.Kind, f.final = Transient, true
	}
	return f
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// HTTPClient is a new http.Client over the Client's pinned round tripper, for
// a library that takes one; its Timeout is 3 minutes. Every hop is held to
// the entry's hosts whatever CheckRedirect the caller sets. A hop of
// net/http's own redirect loop to a host other than its chain's first gets
// the credential check, the first host found through req.Response; a request
// the caller builds to follow a Location has no Response, so it starts a
// chain of its own.
func (c Client) HTTPClient() *http.Client { return c.httpClient(httpClientTimeout) }

// Do sends req and answers a 2xx, or a 304 to a request carrying
// If-None-Match or If-Modified-Since; any other answer is closed and returned
// as a *Failure. Its retry loop resends a GET or HEAD on a Transient failure
// that is not final, 3 attempts from 2 seconds, and no other method, so it
// never sends a quota-spending POST again. An Exception entry's 403, 429 or
// 503 is RateLimited for at least an hour, Whole, and never retried.
func (c Client) Do(req *http.Request) (*http.Response, error) { return c.do(req, true) }

// DoNoRedirect is Do for a provider whose answers never redirect: a 3xx is
// a Permanent failure, its Location never requested.
func (c Client) DoNoRedirect(req *http.Request) (*http.Response, error) { return c.do(req, false) }

func (c Client) do(req *http.Request, follow bool) (*http.Response, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return c.once(req, follow)
	}
	return httpclient.Do(req.Context(), func(ctx context.Context) (*http.Response, error) {
		return c.once(req.Clone(ctx), follow)
	}, httpclient.WithMaxAttempts(fetchAttempts), httpclient.WithBaseDelay(fetchBaseDelay))
}

func (c Client) once(req *http.Request, follow bool) (*http.Response, error) {
	host := req.URL.Hostname()
	hc := c.httpClient(0)
	if !follow {
		hc.CheckRedirect = refuseRedirect
	}
	resp, err := hc.Do(req) // #nosec G704 -- pinned refuses every host outside the entry's Hosts before dialing
	if err != nil {
		return nil, transportFailure(req.Context(), host, err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return resp, nil
	case !follow && resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified:
		httpclient.DrainClose(resp.Body)
		return nil, &Failure{Kind: Permanent, Host: host, Status: resp.StatusCode, Msg: errtext.Say("answered a redirect, which this provider never sends")}
	case resp.StatusCode == http.StatusNotModified:
		if req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != "" {
			return resp, nil
		}
		httpclient.DrainClose(resp.Body)
		return nil, &Failure{Kind: Permanent, Host: resp.Request.URL.Hostname(), Status: resp.StatusCode, Msg: errtext.Say("unsolicited 304")}
	}
	if c.exception {
		switch resp.StatusCode {
		case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
			httpclient.DrainClose(resp.Body)
			return nil, exceptionBackoff(resp, resp.Request.URL.Hostname())
		}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, quirkBody))
	httpclient.DrainClose(resp.Body)
	return nil, classifyAnswer(resp, body, c.quirk, c.credentialed)
}

// exceptionBackoff is an Exception entry's answer to a 403, 429 or 503, its
// robots.txt's 429 included: RateLimited for every op of the provider for an
// hour, or longer when Retry-After says so.
func exceptionBackoff(resp *http.Response, host string) *Failure {
	return &Failure{
		Kind: RateLimited, Host: host, Status: resp.StatusCode, Msg: statusText(resp.StatusCode),
		RetryAfter: max(httpclient.ParseRetryAfterResponse(resp), exceptionPause), Whole: true,
	}
}
