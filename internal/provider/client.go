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

// pinned is what a Client's round trippers share: the entry's hosts,
// Secrets and User-Agent, and for an Exception entry its robots.txt reads,
// under credential from robots, and the call's request cap, which every
// request it admits counts toward, each redirect hop and retry a round trip
// of its own, unless the call is Detached.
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

// sender is the round tripper of one Do attempt, its redirect hops and the
// robots.txt reads they need, first being the host the attempt began on; or,
// with first "", HTTPClient's, whose caller may set its own CheckRedirect or
// follow a Location by hand, so that a hop looks like a first request.
type sender struct {
	p     *pinned
	first string
}

func (s sender) RoundTrip(req *http.Request) (*http.Response, error) { return s.p.send(req, s.first) }

// send refuses req before dialing when its host is not one of the entry's or
// it carries a credential where none may go, and sets the entry's User-Agent.
func (p *pinned) send(req *http.Request, first string) (*http.Response, error) {
	host := req.URL.Hostname()
	if req.URL.Scheme != "https" || !slices.Contains(p.hosts, host) {
		closeBody(req)
		return nil, &Failure{Kind: Permanent, Msg: errtext.Say("the request's host is not one of the provider's hosts")}
	}
	ctx := req.Context()
	req = req.Clone(ctx)
	// The entry's User-Agent replaces the request's after the check, so a
	// Secret only the replaced one spells refuses no request. Referer leaves
	// every hop and every request of HTTPClient's, in any letter case: the
	// URL it names can hold a token the entry lists no Secret for, and ssrf's
	// redirect policy deletes only the canonical key, a caller's CheckRedirect
	// perhaps none.
	dropHeader(req.Header, "User-Agent")
	if first == "" || req.Response != nil {
		dropHeader(req.Header, "Referer")
	}
	if err := p.admitCredential(req, host, first); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.ua)
	sent, _ := ctx.Value(sentKey{}).(*atomic.Int64)
	switch {
	case p.exception:
		if err := p.admitException(req, sent, first); err != nil {
			closeBody(req)
			return nil, err
		}
	case sent != nil:
		sent.Add(1)
	}
	return p.base.RoundTrip(req)
}

// admitCredential refuses req, a request to host, when it carries a
// credential and host is not first.
func (p *pinned) admitCredential(req *http.Request, host, first string) error {
	if host == first || !p.carriesCredential(req) {
		return nil
	}
	closeBody(req)
	if first == "" {
		return &Failure{Kind: Permanent, Host: host, Msg: errtext.Say("a request through HTTPClient carries a credential")}
	}
	return &Failure{Kind: Transient, final: true, Host: first, Msg: errtext.Say("a credentialed request was redirected to another host")}
}

func closeBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

// carriesCredential reports whether req sends a body, an Authorization or
// Cookie header under any letter case, a part the check does not read (an
// opaque target, a Host of its own, trailers), or one of the entry's Secret
// values in a header value, the path or the query, as sent or as a recipient
// reads it after one or two decoding passes (views). A Secret in an encoding
// of the adapter's own, base64 and the like, is beyond any such check.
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

// views is v as a recipient that decodes up to twice may read it, each pass
// percent-only or, when form, also reading '+' as a space. Form then form
// reads as percent then form, since neither '+' nor ' ' is part of an
// escape, so it is left out.
func views(v string, form bool) []string {
	once := decoded(v, false)
	if !form {
		return []string{v, once, decoded(once, false)}
	}
	formed := decoded(v, true)
	return []string{v, once, decoded(once, false), decoded(once, true), formed, decoded(formed, false)}
}

// hasHeader reports a value under name in any letter case: a key set
// straight into the map keeps its own spelling, which Header.Values, reading
// the canonical key, misses.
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
func (p *pinned) admitException(req *http.Request, sent *atomic.Int64, first string) error {
	host := req.URL.Hostname()
	if req.Context().Value(robotsKey{}) == nil {
		if spent(sent) {
			return spentFailure(host)
		}
		if err := p.robotsGate(req, first); err != nil {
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

func (c Client) httpClient(timeout time.Duration, first string) *http.Client {
	return &http.Client{Transport: sender{c.rt, first}, Timeout: timeout, CheckRedirect: checkRedirect}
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
// a library that takes one; its Timeout is 3 minutes. Every request, each
// hop included, is held to the entry's hosts whatever CheckRedirect the
// caller sets, is sent with no Referer, and may carry no credential
// (carriesCredential): one that does is refused, Permanent, before it is
// sent.
func (c Client) HTTPClient() *http.Client { return c.httpClient(httpClientTimeout, "") }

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
	hc := c.httpClient(0, host)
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
