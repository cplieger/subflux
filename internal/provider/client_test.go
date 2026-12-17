package provider_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/internal/dialhook"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

func redirectTo(url string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, url, http.StatusFound) }
}

func TestDialHookKeepsHostPin(t *testing.T) {
	t.Run("an unlisted host never reaches the hook", func(t *testing.T) {
		ctx, calls := recordingHook(t.Context())
		c := clientFor(t, host)
		_, err := get(t, ctx, c, "https://"+other+"/")
		if f := failure(t, err); f.Kind != provider.Permanent || f.Host != "" || strings.Contains(f.Error(), other) {
			t.Errorf("direct: %+v, want Permanent naming no host, not %s", f, other)
		}
		ctx = providertest.Serve(t, ctx, redirectTo("https://"+other+"/x"), host)
		_, err = get(t, ctx, c, "https://"+host+"/")
		if f := failure(t, err); f.Kind != provider.Permanent || f.Host != "" || strings.Contains(f.Error(), other) {
			t.Errorf("redirect: %+v, want Permanent naming no host, not %s", f, other)
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("hook called %d times, want 0", n)
		}
	})
	t.Run("a listed host answers through Serve", func(t *testing.T) {
		ctx := providertest.Serve(t, t.Context(), text("ok"), host)
		got, err := get(t, ctx, clientFor(t, host), "https://"+host+"/")
		if err != nil {
			t.Fatal(err)
		}
		if got != "ok" {
			t.Errorf("body %q, want ok", got)
		}
	})
	t.Run("a GET retries in virtual time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var n atomic.Int64
			ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if n.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_, _ = w.Write([]byte("ok"))
			}), host)
			start := time.Now()
			if _, err := get(t, ctx, clientFor(t, host), "https://"+host+"/"); err != nil {
				t.Fatal(err)
			}
			// httpclient.Do's first wait is the 2 s base with equal jitter.
			if d := time.Since(start); d < time.Second || d > 2*time.Second || n.Load() != 2 {
				t.Errorf("elapsed %v with %d requests, want 1 to 2 s and 2", d, n.Load())
			}
		})
	})
}

// TestRefusedRedirect counts requests at the server, not dials, since a
// retry would reuse the kept-alive connection: the refused chain is sent
// once.
func TestRefusedRedirect(t *testing.T) {
	const (
		from          = "/from-9b1e/start?sig=orig-tok-55"
		path, token   = "/files/x.zip", "tok-7f3a9c"
		loopRequests  = 10
		refusedTarget = path + "?token=" + token
	)
	for name, tc := range map[string]struct {
		to       string
		kind     provider.FailureKind
		requests int64
	}{
		"plain HTTP on the site's host": {"http://" + host + refusedTarget, provider.Permanent, 1},
		"a non-public address":          {"https://127.0.0.1" + refusedTarget, provider.Permanent, 1},
		"an invalid host":               {"https://[2606:4700::1111%25eth0]" + refusedTarget, provider.Transient, 1},
		"a redirect loop":               {from, provider.Transient, loopRequests},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			synctest.Test(t, func(t *testing.T) {
				var sent atomic.Int64
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					sent.Add(1)
					redirectTo(tc.to)(w, r)
				}), host)
				_, err := get(t, ctx, clientFor(t, host), "https://"+host+from)
				if f := failure(t, err); f.Kind != tc.kind || f.Host != host {
					t.Errorf("%+v, want %v on %s", f, tc.kind, host)
				}
				if n := sent.Load(); n != tc.requests {
					t.Errorf("%d requests, want %d: the refused chain is not sent again", n, tc.requests)
				}
				said := logs.String() + "\n" + err.Error() + "\n" + errtext.Line(err)
				for _, mark := range []string{"9b1e", "orig-tok-55", path, token} {
					if strings.Contains(said, mark) {
						t.Errorf("the log or the failure holds %q: %s", mark, said)
					}
				}
			})
		})
	}
}

// TestCredentialedRedirectRefused redirects a to its subdomain x, a hop
// net/http keeps Authorization and Cookie on, under the header key as the
// caller wrote it: a hop that would send a credential, or a Secret in a view
// of x's URL, is refused Transient before x sees a request, and a is asked
// once. Each view has a row that fails without it: the URL as sent, after one
// pass (a Secret holding an escape), after two (a Secret escaped twice), form
// decoding and percent-only decoding of the query; and each header name has a
// row in another letter case.
func TestCredentialedRedirectRefused(t *testing.T) {
	const a, x = "a.example.test", "x.a.example.test"
	for name, tc := range map[string]struct {
		method, header, value, body string
		next, secret                string
		code                        int
	}{
		"an Authorization header":             {http.MethodGet, "Authorization", "Basic zzz", "", "/file", "", http.StatusFound},
		"an Authorization after an empty one": {http.MethodGet, "Authorization", "|Basic zzz", "", "/file", "", http.StatusFound},
		"an authorization key in lower case":  {http.MethodGet, "authorization", "Basic zzz", "", "/file", "", http.StatusFound},
		"a Cookie header":                     {http.MethodGet, "Cookie", "s=1", "", "/file", "", http.StatusFound},
		"a cookie key in lower case":          {http.MethodGet, "cookie", "s=1", "", "/file", "", http.StatusFound},
		"a body":                              {http.MethodPost, "", "", "p=1", "/file", "", http.StatusTemporaryRedirect},
		"a Secret in a header":                {http.MethodGet, "X-Key", key, "", "/file", key, http.StatusFound},
		"a Secret escaped in a header":        {http.MethodGet, "X-Key", url.QueryEscape(escapedSecret), "", "/file", escapedSecret, http.StatusFound},
		"a Secret escaped twice in a header":  {http.MethodGet, "X-Key", url.QueryEscape(url.QueryEscape(escapedSecret)), "", "/file", escapedSecret, http.StatusFound},
		"a query form-decoded, then percent-decoded": {
			http.MethodGet, "", "", "", "/file?k=a+b%2Bc%252Fd", mixedSecret, http.StatusFound,
		},
		"a Secret in the next URL's query":     {http.MethodGet, "", "", "", "/file?k=" + key, key, http.StatusFound},
		"a Secret in the next URL's path":      {http.MethodGet, "", "", "", "/" + key + "/file", key, http.StatusFound},
		"a Secret percent-escaped in its path": {http.MethodGet, "", "", "", "/" + url.QueryEscape(escapedSecret) + "/file", escapedSecret, http.StatusFound},
		"a Secret the decoded path holds":      {http.MethodGet, "", "", "", "/abc+def%2Fghi=/file", escapedSecret, http.StatusFound},
		"a Secret the path holds as sent":      {http.MethodGet, "", "", "", "/" + percentSecret + "/file", percentSecret, http.StatusFound},
		"a Secret the query holds as sent":     {http.MethodGet, "", "", "", "/file?k=" + percentSecret, percentSecret, http.StatusFound},
		"a Secret the decoded query holds":     {http.MethodGet, "", "", "", "/file?k=abc%2bdef%2fghi%3d", escapedSecret, http.StatusFound},
		"a Secret whose + the query keeps":     {http.MethodGet, "", "", "", "/file?k=abc+def%2Fghi%3D", escapedSecret, http.StatusFound},
		"a Secret's space the query sends +":   {http.MethodGet, "", "", "", "/file?k=ab+cd%2fef", spacedSecret, http.StatusFound},
		"a Secret's space sent as an escaped +": {
			http.MethodGet, "", "", "", "/file?k=ab%2Bcd%2Fef", spacedSecret, http.StatusFound,
		},
		"a space and an escape of the Secret's own, form-decoded once": {
			http.MethodGet, "", "", "", "/file?k=a+b%2541", "a b%41", http.StatusFound,
		},
		"a Secret escaped twice":               {http.MethodGet, "", "", "", "/file?k=" + url.QueryEscape(url.QueryEscape(escapedSecret)), escapedSecret, http.StatusFound},
		"a Secret escaped twice in lower case": {http.MethodGet, "", "", "", "/file?k=abc%252bdef%252fghi%253d", escapedSecret, http.StatusFound},
		"a Secret escaped twice in the path":   {http.MethodGet, "", "", "", "/abc%252bdef%252fghi%253d/file", escapedSecret, http.StatusFound},
		"an unreserved byte escaped twice":     {http.MethodGet, "", "", "", "/file?k=%2561bc%252Bdef%252Fghi%253D", escapedSecret, http.StatusFound},
		"an escape of the Secret's own, sent once escaped": {
			http.MethodGet, "", "", "", "/file?k=ab%2541cd", percentSecret, http.StatusFound,
		},
		"an escape of the Secret's own in the path": {
			http.MethodGet, "", "", "", "/ab%2541cd/file", percentSecret, http.StatusFound,
		},
		"a Secret beside a field that does not decode": {
			http.MethodGet, "", "", "", "/file?" + malformedQuery, escapedSecret, http.StatusFound,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var atA, atX atomic.Int64
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Host == x {
						atX.Add(1)
						return
					}
					atA.Add(1)
					http.Redirect(w, r, "https://"+x+tc.next, tc.code)
				}), a, x)
				s := &scripted{}
				if tc.secret != "" {
					providertest.Build(t, entry(s, []string{a, x}, keyField), "api_key: "+tc.secret)
				} else {
					providertest.Build(t, entry(s, []string{a, x}), "")
				}
				req, err := http.NewRequestWithContext(ctx, tc.method, "https://"+a+"/start", strings.NewReader(tc.body))
				if err != nil {
					t.Fatal(err)
				}
				if tc.header != "" {
					for v := range strings.SplitSeq(tc.value, "|") {
						req.Header[tc.header] = append(req.Header[tc.header], v)
					}
				}
				if tc.next == "/file?"+malformedQuery {
					if v, err := url.ParseQuery(malformedQuery); err == nil || v.Get("k") != tc.secret {
						t.Fatalf("url.ParseQuery(%q) = k %q, %v; want %q and an error: the row tests nothing", malformedQuery, v.Get("k"), err, tc.secret)
					}
				}
				_, err = send(s.c, req)
				if f := failure(t, err); f.Kind != provider.Transient || f.Host != a {
					t.Errorf("%+v, want Transient on %s", f, a)
				}
				if n, m := atA.Load(), atX.Load(); n != 1 || m != 0 {
					t.Errorf("%d requests at %s and %d at %s, want 1 and 0", n, a, m, x)
				}
			})
		})
	}
}

// escapedSecret is a Secret that query-escaping changes, so a check that
// looks for its raw form alone misses it in a Referer or a URL.
const escapedSecret = "abc+def/ghi="

// percentSecret holds an escape, so only the URL as sent holds it: decoding
// turns %41 into A.
const percentSecret = "ab%41cd"

// spacedSecret holds a space, which a form's query sends as '+'.
const spacedSecret = "ab cd/ef"

// mixedSecret holds a space and a '+', so only a form pass then a percent
// pass reads it back from a+b%2Bc%252Fd: a second form pass turns its '+'
// into a space, a first percent pass keeps the first '+'.
const mixedSecret = "a b+c/d"

// malformedQuery holds escapedSecret in k beside a field x that does not
// decode, which url.ParseQuery skips while it still decodes k.
const malformedQuery = "x=%zz&k=abc%2bdef%2fghi%3d"

// TestKeylessHopFollowed: a hop to the entry's other host whose URL holds no
// Secret is sent, for an entry with a Secret or none, its query well formed
// or holding a field that does not decode; for a Secret the entry's
// User-Agent spells, which the hop sends but the adapter did not set; and for
// a Secret only a User-Agent the adapter set spells.
func TestKeylessHopFollowed(t *testing.T) {
	const a, x = "a.example.test", "x.a.example.test"
	for name, tc := range map[string]struct{ secret, ua, next string }{
		"no Secret, a malformed query":                  {"", "", "/Movie+Night%20Cut.srt?x=%zz&q=movie+night"},
		"a Secret, a malformed query":                   {key, "", "/Movie+Night%20Cut.srt?x=%zz&q=movie+night"},
		"a Secret, a well-formed query":                 {key, "", "/file.srt?id=42&lang=en"},
		"a Secret the User-Agent spells":                {"cplieger/subflux", "", "/file.srt"},
		"a Secret a path's + does not spell":            {"Movie Night Cut", "", "/Movie+Night%20Cut.srt"},
		"a Secret only the adapter's User-Agent spells": {key, "probe " + key, "/file.srt"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var atX atomic.Int64
				var agents atomic.Pointer[[]string]
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Host == x {
						atX.Add(1)
						uas := r.Header.Values("User-Agent")
						agents.Store(&uas)
						return
					}
					http.Redirect(w, r, "https://"+x+tc.next, http.StatusFound)
				}), a, x)
				s := &scripted{}
				if tc.secret != "" {
					providertest.Build(t, entry(s, []string{a, x}, keyField), "api_key: "+tc.secret)
				} else {
					providertest.Build(t, entry(s, []string{a, x}), "")
				}
				req := request(t, ctx, http.MethodGet, "https://"+a+"/start")
				if tc.ua != "" {
					req.Header.Set("User-Agent", tc.ua)
				}
				if _, err := send(s.c, req); err != nil {
					t.Fatalf("the keyless hop was refused: %v", err)
				}
				if n := atX.Load(); n != 1 {
					t.Errorf("%d requests at %s, want 1", n, x)
				}
				if uas := agents.Load(); uas == nil || len(*uas) != 1 || !ownAgent((*uas)[0]) {
					t.Errorf("%s got User-Agent %v, want subflux's own alone", x, uas)
				}
			})
		})
	}
}

// TestHTTPClientRefusesCredential: each request is refused Permanent on its
// own host before a server sees it.
func TestHTTPClientRefusesCredential(t *testing.T) {
	keyed := func(r *http.Request) { r.Header.Set("Authorization", "Basic zzz") }
	for name, tc := range map[string]struct {
		hop bool
		set func(*http.Request)
	}{
		"an Authorization header":    {false, keyed},
		"a cookie key in lower case": {false, func(r *http.Request) { r.Header["cookie"] = []string{"s=1"} }},
		"a body": {false, func(r *http.Request) {
			r.Method, r.Body = http.MethodPost, io.NopCloser(strings.NewReader("p=1"))
		}},
		"a Secret in the query":          {false, func(r *http.Request) { r.URL.RawQuery = "k=" + url.QueryEscape(escapedSecret) }},
		"an opaque target":               {false, func(r *http.Request) { r.URL.Opaque = "//" + hostA + "/start" }},
		"a Host of its own":              {false, func(r *http.Request) { r.Host = "elsewhere.example.test" }},
		"a declared trailer":             {false, func(r *http.Request) { r.Trailer = http.Header{"X-Key": nil} }},
		"a keyed hop":                    {true, keyed},
		"a keyed hop with no Response":   {true, func(r *http.Request) { r.Response = nil; keyed(r) }},
		"a hop given a Host of its own":  {true, func(r *http.Request) { r.Host = "elsewhere.example.test" }},
		"a hop given a declared trailer": {true, func(r *http.Request) { r.Trailer = http.Header{"X-Key": nil} }},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				k := keyedSite(t)
				hc := k.s.c.HTTPClient()
				req := request(t, k.ctx, http.MethodGet, "https://"+hostA+"/start")
				refused, reachedA := hostA, int64(0)
				if tc.hop {
					refused, reachedA = hostX, 1
					hc.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
						tc.set(r)
						return nil
					}
				} else {
					tc.set(req)
				}
				resp, err := hc.Do(req)
				if err == nil {
					resp.Body.Close()
					t.Fatal("the request was sent")
				}
				if f := failure(t, err); f.Kind != provider.Permanent || f.Host != refused {
					t.Errorf("%+v, want Permanent on %s", f, refused)
				}
				if n, m := k.atA.Load(), k.atX.Load(); n != reachedA || m != 0 {
					t.Errorf("%d requests at %s and %d at %s, want %d and 0", n, hostA, m, hostX, reachedA)
				}
			})
		})
	}
	t.Run("a Location followed by hand", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			k := keyedSite(t)
			hc := k.s.c.HTTPClient()
			hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			resp, err := hc.Do(request(t, k.ctx, http.MethodGet, "https://"+hostA+"/start"))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			next := request(t, k.ctx, http.MethodGet, resp.Header.Get("Location"))
			keyed(next)
			if resp, err = hc.Do(next); err == nil {
				resp.Body.Close()
				t.Fatal("the hand-built hop was sent")
			}
			if f := failure(t, err); f.Kind != provider.Permanent || f.Host != hostX {
				t.Errorf("%+v, want Permanent on %s", f, hostX)
			}
			if m := k.atX.Load(); m != 0 {
				t.Errorf("%d requests at %s, want 0", m, hostX)
			}
		})
	})
	t.Run("a context a Do call carried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			k := keyedSite(t)
			resp, err := k.s.c.Do(request(t, k.ctx, http.MethodGet, "https://"+hostX+"/file"))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			next := request(t, resp.Request.Context(), http.MethodGet, "https://"+hostX+"/file")
			keyed(next)
			if resp, err = k.s.c.HTTPClient().Do(next); err == nil {
				resp.Body.Close()
				t.Fatal("the request was sent")
			}
			if f := failure(t, err); f.Kind != provider.Permanent || f.Host != hostX {
				t.Errorf("%+v, want Permanent on %s", f, hostX)
			}
			if m := k.atX.Load(); m != 1 {
				t.Errorf("%d requests at %s, want the Do call's alone", m, hostX)
			}
		})
	})
}

// TestHTTPClientFollowsKeylessHop: mapread's GET, given a Referer in lower
// case and a CheckRedirect that keeps net/http's, reaches both hosts with no
// Referer.
func TestHTTPClientFollowsKeylessHop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := keyedSite(t)
		hc := k.s.c.HTTPClient()
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
		req := request(t, k.ctx, http.MethodGet, "https://"+hostA+"/start")
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-Github-Api-Version", "2022-11-28")
		req.Header["referer"] = []string{"https://" + hostA + "/private?t=1"}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatalf("the keyless chain was refused: %v", err)
		}
		resp.Body.Close()
		if n, m, r := k.atA.Load(), k.atX.Load(), k.referred.Load(); n != 1 || m != 1 || r != 0 {
			t.Errorf("%d requests at %s and %d at %s, %d with a Referer; want 1, 1 and 0", n, hostA, m, hostX, r)
		}
	})
}

// TestHTTPClientRobotsRedirect: an Exception entry's first HTTPClient request
// reads robots.txt through a redirect to the entry's other host; one whose
// Location holds the Secret is refused before that host sees it, and the
// host is then held.
func TestHTTPClientRobotsRedirect(t *testing.T) {
	for name, tc := range map[string]struct {
		next string
		sent bool
	}{
		"a keyless robots.txt hop": {"/robots.txt", true},
		"a keyed robots.txt hop":   {"/robots.txt?k=" + url.QueryEscape(escapedSecret), false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var atA, atX atomic.Int64
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Host == hostX:
						atX.Add(1)
						_, _ = io.WriteString(w, "User-agent: *\nAllow: /\n")
					case r.URL.Path == "/robots.txt":
						http.Redirect(w, r, "https://"+hostX+tc.next, http.StatusFound)
					default:
						atA.Add(1)
					}
				}), hostA, hostX)
				s := &scripted{}
				e := entry(s, []string{hostA, hostX}, keyField)
				e.Exception, e.UserAgent = true, exceptionUA
				providertest.Build(t, e, "api_key: "+escapedSecret)
				hc := s.c.HTTPClient()
				for range 2 {
					resp, err := hc.Do(request(t, ctx, http.MethodGet, "https://"+hostA+"/file"))
					switch {
					case tc.sent && err != nil:
						t.Fatalf("the request was refused: %v", err)
					case tc.sent:
						resp.Body.Close()
					case err == nil:
						resp.Body.Close()
						t.Fatal("the request was sent")
					default:
						if f := failure(t, err); f.Kind != provider.RateLimited || f.Host != hostA {
							t.Errorf("%+v, want %s held", f, hostA)
						}
					}
				}
				wantA, wantX := int64(0), int64(0)
				if tc.sent {
					wantA, wantX = 2, 1
				}
				if n, m := atA.Load(), atX.Load(); n != wantA || m != wantX {
					t.Errorf("%d requests at %s and %d at %s, want %d and %d", n, hostA, m, hostX, wantA, wantX)
				}
			})
		})
	}
}

// TestDoFollowsKeyedReturn: a Do chain that leaves its first host with no
// credential comes back to it with the Secret, and its hop to the other host
// goes without the adapter's lower-case Referer.
func TestDoFollowsKeyedReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var atA, atX, referredAtX atomic.Int64
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Host == hostX:
				atX.Add(1)
				if hasReferer(r.Header) {
					referredAtX.Add(1)
				}
				http.Redirect(w, r, "https://"+hostA+"/back?k="+url.QueryEscape(escapedSecret), http.StatusFound)
			case r.URL.Path == "/start":
				atA.Add(1)
				http.Redirect(w, r, "https://"+hostX+"/clean", http.StatusFound)
			default:
				atA.Add(1)
			}
		}), hostA, hostX)
		s := &scripted{}
		providertest.Build(t, entry(s, []string{hostA, hostX}, keyField), "api_key: "+escapedSecret)
		req := request(t, ctx, http.MethodGet, "https://"+hostA+"/start")
		req.Header["referer"] = []string{"https://" + hostA + "/private?t=1"}
		if _, err := send(s.c, req); err != nil {
			t.Fatalf("the chain back to the first host was refused: %v", err)
		}
		if n, m, r := atA.Load(), atX.Load(), referredAtX.Load(); n != 2 || m != 1 || r != 0 {
			t.Errorf("%d requests at %s and %d at %s, %d of them with a Referer; want 2, 1 and 0", n, hostA, m, hostX, r)
		}
	})
}

const hostA, hostX = "a.example.test", "x.a.example.test"

type keyedHosts struct {
	s        *scripted
	ctx      context.Context
	atA, atX atomic.Int64
	referred atomic.Int64
}

// keyedSite serves hostA, which redirects to hostX, for an entry over both
// whose Secret is escapedSecret.
func keyedSite(t *testing.T) *keyedHosts {
	t.Helper()
	k := &keyedHosts{s: &scripted{}}
	k.ctx = providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasReferer(r.Header) {
			k.referred.Add(1)
		}
		if r.Host == hostX {
			k.atX.Add(1)
			return
		}
		k.atA.Add(1)
		http.Redirect(w, r, "https://"+hostX+"/file", http.StatusFound)
	}), hostA, hostX)
	providertest.Build(t, entry(k.s, []string{hostA, hostX}, keyField), "api_key: "+escapedSecret)
	return k
}

func hasReferer(h http.Header) bool {
	for name := range h {
		if strings.EqualFold(name, "Referer") {
			return true
		}
	}
	return false
}

// TestTransportFailureResent counts the dials a GET makes, since no request
// reaches a server: a failure a resend can pass is sent 3 times, one a resend
// meets again once, both Transient, and every ssrf proxy reason has a row.
func TestTransportFailureResent(t *testing.T) {
	const once, resent = 1, 3
	type row struct {
		err   error
		dials int64
	}
	rows := map[string]row{
		"a private answer during a router outage": {ssrf.NewError(ssrf.KindNonPublicIP, "SSRF dial: resolved IP is not public", nil), resent},
		"an answer the address policy refused":    {ssrf.NewError(ssrf.KindPolicyDenied, "SSRF dial: policy denied the resolved IP", nil), resent},
		"a SERVFAIL": {ssrf.NewError(ssrf.KindDNSFailed, "the DNS lookup failed",
			&net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}), resent},
		"a resolver deadline": {ssrf.NewError(ssrf.KindDNSFailed, "the DNS lookup failed",
			&net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true, UnwrapErr: context.DeadlineExceeded}), resent},
		"a dial deadline below the call":    {&net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}, resent},
		"a deadline marked Permanent":       {httpclient.Permanent(&net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}), once},
		"a proxy outage marked Permanent":   {httpclient.Permanent(&ssrf.ProxyError{Reason: ssrf.ProxyTimeout}), once},
		"a refused answer marked Permanent": {httpclient.Permanent(ssrf.NewError(ssrf.KindNonPublicIP, "SSRF dial: resolved IP is not public", nil)), once},
		"a Failure marked Permanent":        {httpclient.Permanent(&provider.Failure{Kind: provider.Transient, Host: host, Msg: errtext.Say("a resendable failure")}), once},
		"a refused connection":              {&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, resent},
		"an untrusted certificate":          {&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, once},
		"an error no cause names":           {errors.New("the peer spoke no HTTP"), once},
	}
	proxy := map[ssrf.ProxyReason]int64{
		ssrf.ProxyFuncFailed: once, ssrf.ProxyInvalidURL: once, ssrf.ProxySchemeRefused: once, ssrf.ProxyFixedHostInvalid: once,
		ssrf.ProxyTLSFailed: once, ssrf.ProxyAuthRequired: once, ssrf.ProxyRefused: once, ssrf.ProxyBadResponse: once,
		ssrf.ProxyLookupFailed: resent, ssrf.ProxyDialFailed: resent, ssrf.ProxyTimeout: resent, ssrf.ProxyClosed: resent,
		ssrf.ProxyUnavailable: resent,
	}
	// ssrf exports no list of its reasons, so the walk ends at the first value
	// past ssrf's label table: a reason ssrf appends without a label is not
	// seen here.
	for r := ssrf.ProxyFuncFailed; !strings.HasPrefix(r.String(), "ProxyReason("); r++ {
		dials, ok := proxy[r]
		if !ok {
			t.Fatalf("no row for the proxy reason %v: say whether a resend can pass it", r)
		}
		rows["the proxy's "+r.String()] = row{&ssrf.ProxyError{Reason: r}, dials}
	}
	for name, tc := range rows {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var dials atomic.Int64
				ctx := dialhook.With(t.Context(), func(context.Context, string, string) (net.Conn, error) {
					dials.Add(1)
					return nil, tc.err
				})
				_, err := get(t, ctx, clientFor(t, host), "https://"+host+"/")
				if f := failure(t, err); f.Kind != provider.Transient || f.Host != host {
					t.Errorf("%+v, want Transient on %s", f, host)
				}
				if n := dials.Load(); n != tc.dials {
					t.Errorf("%d dials, want %d", n, tc.dials)
				}
			})
		})
	}
}

func TestServeIsolatedUnderParallel(t *testing.T) {
	for _, name := range []string{"a", "b"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := providertest.Serve(t, t.Context(), text(name), host)
			c := clientFor(t, host, other)
			for i := range 50 {
				got, err := get(t, ctx, c, fmt.Sprintf("https://%s/%d", host, i))
				if err != nil {
					t.Fatal(err)
				}
				if got != name {
					t.Fatalf("request %d answered %q, want %q", i, got, name)
				}
			}
			if _, err := send(c, request(t, ctx, http.MethodPost, "https://"+other+"/")); err == nil {
				t.Error("a host no Serve lists answered")
			}
		})
	}
}

func TestHTTPClientKeepsHostPin(t *testing.T) {
	const gh = "github.com"
	c := clientFor(t, gh)
	t.Run("every hop is pinned", func(t *testing.T) {
		ctx, calls := recordingHook(t.Context())
		ctx = providertest.Serve(t, ctx, redirectTo("https://"+other+"/asset"), gh)
		hc := c.HTTPClient()
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
		resp, err := hc.Do(request(t, ctx, http.MethodGet, "https://"+gh+"/release"))
		if err == nil {
			resp.Body.Close()
			t.Fatal("redirect to an unlisted host answered")
		}
		if f := failure(t, err); f.Kind != provider.Permanent || f.Host != "" || strings.Contains(f.Error(), other) {
			t.Errorf("%+v, want Permanent naming no host, not %s", f, other)
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("unlisted host dialed %d times", n)
		}
	})
	t.Run("a fresh client each call", func(t *testing.T) {
		if a, b := c.HTTPClient(), c.HTTPClient(); a == b {
			t.Error("HTTPClient returned one client twice")
		}
	})
}

// TestHTTPClientTimeout: a call under a context with no deadline ends at
// the client's 3-minute Timeout.
func TestHTTPClientTimeout(t *testing.T) {
	const gh = "github.com"
	synctest.Test(t, func(t *testing.T) {
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}), gh)
		start := time.Now()
		resp, err := clientFor(t, gh).HTTPClient().Do(request(t, ctx, http.MethodGet, "https://"+gh+"/stall"))
		if err != nil {
			t.Fatal(err)
		}
		// Over net.Pipe the cancelled read can end as EOF or as an error;
		// either way it ends at the Timeout, and with no Timeout the bubble
		// deadlocks.
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if len(b) != 0 {
			t.Fatalf("read %q from a stalled body", b)
		}
		if d := time.Since(start); d != 3*time.Minute {
			t.Errorf("ended after %v, want 3m", d)
		}
	})
}

func TestUnsolicited304Permanent(t *testing.T) {
	ctx := providertest.Serve(t, t.Context(), status(http.StatusNotModified), host)
	c := clientFor(t, host)
	_, err := get(t, ctx, c, "https://"+host+"/")
	if f := failure(t, err); f.Kind != provider.Permanent || f.Status != http.StatusNotModified {
		t.Errorf("unsolicited: %+v, want Permanent 304", f)
	}
	for _, h := range []string{"If-None-Match", "If-Modified-Since"} {
		req := request(t, ctx, http.MethodGet, "https://"+host+"/")
		req.Header.Set(h, `"v1"`)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", h, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotModified {
			t.Errorf("%s: status %d, want 304", h, resp.StatusCode)
		}
	}
}

func TestClientOwnsUserAgent(t *testing.T) {
	var got atomic.Value
	ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got.Store(r.UserAgent())
	}), host)
	req := request(t, ctx, http.MethodGet, "https://"+host+"/")
	req.Header.Set("User-Agent", "adapter/2")
	if _, err := send(clientFor(t, host), req); err != nil {
		t.Fatal(err)
	}
	if ua, _ := got.Load().(string); !ownAgent(ua) {
		t.Errorf("User-Agent %q, want subflux's own over the adapter's", ua)
	}
	e := entry(&scripted{}, []string{host})
	e.UserAgent = "Mozilla/5.0"
	if _, err := provider.Build(e, providertest.Config(t, e, ""), new(provider.Robots), nil); err == nil {
		t.Error("built an entry that is no Exception with its own User-Agent")
	}
}

func TestDoNoRedirect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n atomic.Int64
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.Add(1)
			if r.URL.Path == "/moved" {
				http.Redirect(w, r, "https://"+host+"/there", http.StatusFound)
				return
			}
			_, _ = w.Write([]byte("ok"))
		}), host)
		c := clientFor(t, host)
		resp, err := c.DoNoRedirect(request(t, ctx, http.MethodGet, "https://"+host+"/moved"))
		if err == nil {
			_ = resp.Body.Close()
		}
		if f := failure(t, err); f.Kind != provider.Permanent || f.Status != http.StatusFound {
			t.Errorf("%+v, want Permanent with the 302", f)
		}
		if got := n.Load(); got != 1 {
			t.Errorf("%d requests, want 1: the Location is never asked", got)
		}
		if body, err := get(t, ctx, c, "https://"+host+"/moved"); err != nil || body != "ok" {
			t.Errorf("Do: %q, %v; want the redirect followed", body, err)
		}
	})
}

// TestRefusedHostIsNotNamed pins that a request to a host off the entry's
// list fails naming no host: a server chose it, and it can echo a key.
func TestRefusedHostIsNotNamed(t *testing.T) {
	c := clientFor(t, host)
	_, err := get(t, t.Context(), c, "https://key-markera1b2c3d4.example.test/")
	if f := failure(t, err); f.Kind != provider.Permanent || f.Host != "" || strings.Contains(errtext.Line(err), "markera1b2c3d4") {
		t.Errorf("%+v (%s), want Permanent naming no host", f, errtext.Line(err))
	}
}
