package provider

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// The robots.txt rules for an Exception entry, RFC 9309
// (https://www.rfc-editor.org/rfc/rfc9309).
const (
	robotsProduct = "subflux"
	// robotsMaxBody is the 500 KiB RFC 9309 2.5 requires a crawler to parse;
	// the rest of a longer file is ignored.
	robotsMaxBody = 500 << 10
	robotsTTL     = 24 * time.Hour
	// robotsRetry is how long a host whose robots.txt answered 5xx or could
	// not be reached stays refused (RFC 9309 2.3.1.4 reads it as disallowing
	// every path). Its refusal is RateLimited, so the funnel pauses the call
	// until then instead of retrying into it.
	robotsRetry     = time.Hour
	robotsRedirects = 5 // RFC 9309 2.3.1.2
	// robotsCredentials bounds the verdicts kept per host, one per
	// credential, the least recently used dropped first.
	robotsCredentials = 4
)

// robotsRule is one allow or disallow line, its pattern normalized.
type robotsRule struct {
	pattern string
	allow   bool
}

// robotsRules is what a robots.txt says to subflux; nil allows every path.
type robotsRules []robotsRule

// parseRobots reads body's group for subflux: every group naming the product
// token, else every "*" group, merged (RFC 9309 2.2.1). A leading UTF-8 BOM
// is dropped, as 2.2 allows, so it never hides the first line's key.
func parseRobots(body []byte) robotsRules {
	var p robotsParser
	body = bytes.TrimPrefix(body, []byte("\uFEFF"))
	for line := range bytes.FieldsFuncSeq(body, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if i := bytes.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if key, value, ok := bytes.Cut(line, []byte(":")); ok {
			p.line(strings.ToLower(string(bytes.TrimSpace(key))), string(bytes.TrimSpace(value)))
		}
	}
	if p.ownSeen {
		return p.own
	}
	return p.star
}

// robotsParser is parseRobots' state: the rules of the groups naming
// subflux and of the "*" groups, and which kind the current group is.
type robotsParser struct {
	own, star                       robotsRules
	ownSeen, inOwn, inStar, inRules bool
}

func (p *robotsParser) line(key, value string) {
	switch key {
	case "user-agent":
		if p.inRules {
			p.inOwn, p.inStar, p.inRules = false, false, false
		}
		switch {
		case strings.EqualFold(productToken(value), robotsProduct):
			p.inOwn, p.ownSeen = true, true
		case value == "*":
			p.inStar = true
		}
	case "allow", "disallow":
		p.inRules = true
		if value == "" {
			return
		}
		r := robotsRule{pattern: normalize(value, false), allow: key == "allow"}
		if p.inOwn {
			p.own = append(p.own, r)
		}
		if p.inStar {
			p.star = append(p.star, r)
		}
	}
}

// productToken is v's leading run of the characters RFC 9309 2.2.1 allows
// in a product token, so "subflux/1.0" names subflux.
func productToken(v string) string {
	for i := range len(v) {
		if c := v[i]; c != '-' && c != '_' && (c|0x20 < 'a' || c|0x20 > 'z') {
			return v[:i]
		}
	}
	return v
}

// allowed reports whether uri, a request's path and query, may be fetched:
// the longest matching pattern decides, allow winning a tie (RFC 9309
// 2.2.2), and /robots.txt is always allowed.
func (rs robotsRules) allowed(uri string) bool {
	path := normalize(uri, true)
	if path == "/robots.txt" {
		return true
	}
	best, allow := -1, true
	for _, r := range rs {
		if n := len(r.pattern); n >= best && robotsMatch(r.pattern, path) {
			if n > best || r.allow {
				allow = r.allow
			}
			best = n
		}
	}
	return allow
}

// robotsMatch reports whether pattern matches path from its start: "*"
// matches any run of octets and a final "$" anchors the end.
func robotsMatch(pattern, path string) bool {
	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = pattern[:len(pattern)-1]
	}
	p, s := 0, 0
	star, mark := -1, 0
	for s < len(path) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, s
			p++
		case p < len(pattern) && pattern[p] == path[s]:
			p++
			s++
		case p == len(pattern) && !anchored:
			return true
		case star >= 0:
			mark++
			s, p = mark, star+1
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}

// normalize percent-decodes the unreserved characters, upper-cases the hex
// of every other escape and escapes every octet outside US-ASCII, so a
// pattern and a path compare octet by octet (RFC 9309 2.2.2). A path also
// escapes "*" and "$", which only a pattern reads as special (2.2.3).
func normalize(s string, path bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			d := unhex(s[i+1])<<4 | unhex(s[i+2])
			if unreserved(d) {
				b.WriteByte(d)
			} else {
				b.WriteByte('%')
				b.WriteByte(hex[d>>4])
				b.WriteByte(hex[d&15])
			}
			i += 2
		case c >= 0x80 || path && (c == '*' || c == '$'):
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'
}

func unhex(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return c | 0x20 - 'a' + 10
}

func unreserved(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z' || c == '-' || c == '.' || c == '_' || c == '~'
}

// Robots is the robots.txt state the Clients built over it share, by
// provider and host, so a fresh adapter keeps a host's hold and its
// credential's fresh verdict. The zero value is ready.
type Robots struct {
	hosts  map[robotsSite]*robotsHost
	listed []ProviderID
	mu     sync.Mutex
}

type robotsSite struct {
	id   ProviderID
	host string
}

// Retain drops the state of every provider the last Retain listed and ids
// does not, so a provider only tested, never listed, keeps its hold
// through an unrelated save.
func (r *Robots) Retain(ids []ProviderID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for s := range r.hosts {
		if slices.Contains(r.listed, s.id) && !slices.Contains(ids, s.id) {
			delete(r.hosts, s)
		}
	}
	r.listed = slices.Clone(ids)
}

func (r *Robots) host(id ProviderID, host string) *robotsHost {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hosts == nil {
		r.hosts = map[robotsSite]*robotsHost{}
	}
	s := robotsSite{id: id, host: host}
	h, ok := r.hosts[s]
	if !ok {
		h = &robotsHost{turn: make(chan struct{}, 1)}
		r.hosts[s] = h
	}
	return h
}

// robotsHost is one provider's host: its hold, which every credential
// shares since a 5xx or an unreachable host says nothing of the request's
// headers, and a verdict per credential, whose headers the GET carries.
// turn, a one-slot channel, is held for every read and write of the other
// fields, so concurrent first requests to a host send one robots.txt GET.
type robotsHost struct {
	refusedUntil time.Time
	turn         chan struct{}
	refusal      errtext.Said
	verdicts     []*robotsVerdict // most recently used first
}

type robotsVerdict struct {
	checked    time.Time // zero: to fetch
	rules      robotsRules
	credential [32]byte
}

// verdict returns credential's verdict marked most recently used, or a new
// one that keep adds once a fetch fills it; h.turn is held.
func (h *robotsHost) verdict(credential [32]byte) *robotsVerdict {
	i := slices.IndexFunc(h.verdicts, func(v *robotsVerdict) bool { return v.credential == credential })
	if i < 0 {
		return &robotsVerdict{credential: credential}
	}
	v := h.verdicts[i]
	h.verdicts = slices.Insert(slices.Delete(h.verdicts, i, i+1), 0, v)
	return v
}

// keep makes v most recently used, dropping the least recently used past
// robotsCredentials; h.turn is held.
func (h *robotsHost) keep(v *robotsVerdict) {
	if len(h.verdicts) > 0 && h.verdicts[0] == v {
		return
	}
	h.verdicts = slices.Insert(h.verdicts, 0, v)
	if len(h.verdicts) > robotsCredentials {
		clear(h.verdicts[robotsCredentials:])
		h.verdicts = h.verdicts[:robotsCredentials]
	}
}

// robotsKey marks the context of a robots.txt GET, which the gate skips.
type robotsKey struct{}

// robotsGate refuses req before dialing when its host's robots.txt, fetched
// first when unknown or a day old, disallows its path or could not be read.
func (p *pinned) robotsGate(req *http.Request, first string) error {
	host := req.URL.Hostname()
	h := p.robots.host(p.id, host)
	ctx := req.Context()
	select {
	case h.turn <- struct{}{}:
	case <-ctx.Done():
		return transportFailure(ctx, host, ctx.Err())
	}
	defer func() { <-h.turn }()
	now := time.Now()
	if now.Before(h.refusedUntil) {
		return &Failure{Kind: RateLimited, Host: host, RetryAfter: h.refusedUntil.Sub(now), Msg: h.refusal}
	}
	v := h.verdict(p.credential)
	if v.checked.IsZero() || now.Sub(v.checked) >= robotsTTL {
		if err := p.fetchRobots(req, h, v, first); err != nil {
			return err
		}
		h.keep(v)
	}
	if !v.rules.allowed(req.URL.RequestURI()) {
		// The path is left out: a redirect hop's is the server's, and can
		// carry a token no redaction knows.
		return &Failure{Kind: Permanent, Host: host, Msg: errtext.Say("robots.txt disallows the path")}
	}
	return nil
}

// fetchRobots GETs req's host's robots.txt with req's headers, less its
// body's and its validators, and records the verdict in v, or the host's
// hold in h; h.turn is held.
// A 429 records nothing, so the GET is sent again once the pause it returns
// lifts.
func (p *pinned) fetchRobots(req *http.Request, h *robotsHost, v *robotsVerdict, first string) error {
	ctx := req.Context()
	host := req.URL.Hostname()
	rreq, err := http.NewRequestWithContext(context.WithValue(ctx, robotsKey{}, true), http.MethodGet, "https://"+req.URL.Host+"/robots.txt", http.NoBody) // #nosec G704 -- req's host, which p pinned before this gate ran
	if err != nil {
		return transportFailure(ctx, host, err)
	}
	rreq.Header = req.Header.Clone()
	rreq.Header.Del("Content-Type")
	rreq.Header.Del("Content-Length")
	rreq.Header.Del("If-None-Match")
	rreq.Header.Del("If-Modified-Since")
	c := &http.Client{Transport: sender{p, first}, CheckRedirect: ssrf.SafeRedirectPolicy(func(_ *http.Request, via []*http.Request) error {
		if len(via) >= robotsRedirects {
			return http.ErrUseLastResponse
		}
		return nil
	})}
	resp, err := c.Do(rreq) // #nosec G704 -- p refuses every host outside the entry's Hosts before dialing
	if err != nil {
		if isSpent(err) {
			// The call ran out of requests, which says nothing of the file.
			return spentFailure(host)
		}
		if ctx.Err() != nil {
			return transportFailure(ctx, host, err)
		}
		return h.refuse(host, httpclient.CauseOf(err), 0)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		body, err := io.ReadAll(io.LimitReader(resp.Body, robotsMaxBody))
		if err != nil {
			if ctx.Err() != nil {
				return transportFailure(ctx, host, err)
			}
			return h.refuse(host, httpclient.CauseOf(err), 0)
		}
		v.rules = parseRobots(body)
	case code == http.StatusTooManyRequests:
		return exceptionBackoff(resp, host)
	case code >= 500:
		return h.refuse(host, 0, code)
	default:
		v.rules = nil
	}
	v.checked = time.Now()
	return nil
}

// refuse holds the host for robotsRetry and forgets every verdict, so each
// credential asks again once the hold lifts. The hold's message is built
// from cause or status alone: every credential reads it and each wrapper
// redacts only its own secrets, so error text could carry another's.
func (h *robotsHost) refuse(host string, cause httpclient.Cause, status int) error {
	why := errtext.Say("robots.txt could not be read: %s", errtext.Own(cause.String()))
	if status != 0 {
		why = errtext.Say("robots.txt answered %d", status)
	}
	h.verdicts = nil
	h.refusedUntil = time.Now().Add(robotsRetry)
	h.refusal = why
	return &Failure{Kind: RateLimited, Host: host, RetryAfter: robotsRetry, Msg: why}
}
