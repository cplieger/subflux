package provider_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

const exceptionUA = "Mozilla/5.0 (test)"

// site is an Exception entry's host: robots answers /robots.txt (nil: 404)
// and answer every other path (nil: 200).
type site struct {
	robots http.HandlerFunc
	answer http.HandlerFunc
	seen   []*http.Request
	mu     sync.Mutex
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r)
	robots, answer := s.robots, s.answer
	s.mu.Unlock()
	switch {
	case r.URL.Path != "/robots.txt":
		if answer != nil {
			answer(w, r)
		}
	case robots != nil:
		robots(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *site) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, r := range s.seen {
		out = append(out, r.URL.RequestURI())
	}
	return out
}

func (s *site) set(robots, answer http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.robots, s.answer = robots, answer
}

// exceptionAdapter builds an Exception entry with an API key whose Search
// GETs each of paths on host in turn, stopping at the first failure, and
// whose Fetch GETs the token's path.
func exceptionAdapter(t *testing.T, paths ...string) provider.Adapter {
	t.Helper()
	s := &scripted{
		search: func(ctx context.Context, c provider.Client, _ provider.Query) ([]provider.Candidate, error) {
			for _, p := range paths {
				req := request(t, ctx, http.MethodGet, "https://"+host+p)
				req.Header.Set("X-Adapter", "yes")
				req.Header.Set("If-None-Match", `"content"`)
				if _, err := send(c, req); err != nil {
					return nil, err
				}
			}
			return nil, nil
		},
		fetch: func(ctx context.Context, c provider.Client, r provider.Ref) ([]byte, error) {
			_, err := get(t, ctx, c, "https://"+host+r.Token())
			return nil, err
		},
	}
	e := entry(s, []string{host}, provider.KeyLogin)
	e.Exception, e.UserAgent = true, exceptionUA
	return providertest.Build(t, e, provider.Account{APIKey: masked.NewSecret(key)})
}

func robotsFile(body string) http.HandlerFunc { return text(body).ServeHTTP }

func statusWith(code int, retryAfter string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(code)
	}
}

func TestExceptionRules(t *testing.T) {
	t.Run("robots.txt is read once a day with the adapter's headers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &site{robots: robotsFile("User-agent: *\nDisallow: /private\n")}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := exceptionAdapter(t, "/a")
			for range 2 {
				if _, err := a.Search(ctx, provider.Query{}); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(24 * time.Hour)
			if _, err := a.Search(ctx, provider.Query{}); err != nil {
				t.Fatal(err)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/a", "/a", "/robots.txt", "/a"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
			r := s.seen[0]
			if r.UserAgent() != exceptionUA || r.Header.Get("X-Adapter") != "yes" {
				t.Errorf("robots.txt asked with agent %q and X-Adapter %q, want the adapter's", r.UserAgent(), r.Header.Get("X-Adapter"))
			}
			if v := r.Header.Get("If-None-Match"); v != "" {
				t.Errorf("robots.txt asked with the content request's If-None-Match %q", v)
			}
		})
	})
	t.Run("a disallowed path is refused before it is sent", func(t *testing.T) {
		for name, robots := range map[string]string{
			"for subflux":     "User-agent: other\nDisallow: /\n\nUser-agent: Subflux\nDisallow: /private\n",
			"for every agent": "User-agent: *\nDisallow: /private\n",
			"by a wildcard":   "User-agent: *\nAllow: /\nDisallow: /*/x$\n",
		} {
			t.Run(name, func(t *testing.T) {
				s := &site{robots: robotsFile(robots)}
				ctx := providertest.Serve(t, t.Context(), s, host)
				_, err := exceptionAdapter(t, "/private/x").Search(ctx, provider.Query{})
				if f := failure(t, err); f.Kind != provider.Permanent {
					t.Errorf("%+v, want Permanent", f)
				}
				if got := s.paths(); !slices.Equal(got, []string{"/robots.txt"}) {
					t.Errorf("requests %v, want robots.txt only", got)
				}
			})
		}
	})
	t.Run("a disallowed redirect hop's path stays out of the failure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const token = "tok-7f3a9c"
			s := &site{robots: robotsFile("User-agent: *\nDisallow: /private\n"), answer: redirectTo("/private/" + token)}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := exceptionAdapter(t, "/a").Search(ctx, provider.Query{})
			if f := failure(t, err); f.Kind != provider.Permanent || strings.Contains(f.Error(), token) {
				t.Errorf("%v, want Permanent without the hop's path", f)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/a"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
		})
	})
	t.Run("subflux's own group overrides every agent's", func(t *testing.T) {
		s := &site{robots: robotsFile("User-agent: *\nDisallow: /\n\nUser-agent: subflux\nAllow: /private\n")}
		ctx := providertest.Serve(t, t.Context(), s, host)
		if _, err := exceptionAdapter(t, "/private/x").Search(ctx, provider.Query{}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a robots.txt 4xx allows every path", func(t *testing.T) {
		for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone} {
			t.Run(strconv.Itoa(code), func(t *testing.T) {
				s := &site{robots: statusWith(code, "")}
				ctx := providertest.Serve(t, t.Context(), s, host)
				if _, err := exceptionAdapter(t, "/private").Search(ctx, provider.Query{}); err != nil {
					t.Fatal(err)
				}
				if got := s.paths(); !slices.Equal(got, []string{"/robots.txt", "/private"}) {
					t.Errorf("requests %v", got)
				}
			})
		}
	})
	t.Run("an unreadable robots.txt refuses the host for an hour", func(t *testing.T) {
		for name, robots := range map[string]http.HandlerFunc{
			"503":           statusWith(http.StatusServiceUnavailable, ""),
			"network error": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		} {
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := &site{robots: robots}
					ctx := providertest.Serve(t, t.Context(), s, host)
					a := exceptionAdapter(t, "/a")
					for _, wait := range []time.Duration{0, time.Hour - time.Second} {
						time.Sleep(wait)
						_, err := a.Search(ctx, provider.Query{})
						if f := failure(t, err); f.Kind != provider.RateLimited || f.RetryAfter <= 0 || f.RetryAfter > time.Hour {
							t.Errorf("after %v: %+v, want RateLimited until the retry", wait, f)
						}
					}
					if got := s.paths(); !slices.Equal(got, []string{"/robots.txt"}) {
						t.Errorf("requests within the hour %v, want one robots.txt", got)
					}
					s.set(nil, nil)
					time.Sleep(time.Second)
					if _, err := a.Search(ctx, provider.Query{}); err != nil {
						t.Fatal(err)
					}
					if got := s.paths(); !slices.Equal(got, []string{"/robots.txt", "/robots.txt", "/a"}) {
						t.Errorf("requests %v, want robots.txt asked again after the hour", got)
					}
				})
			})
		}
	})
	t.Run("a robots.txt 429 pauses and is asked again", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &site{robots: statusWith(http.StatusTooManyRequests, "7200")}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := exceptionAdapter(t, "/a")
			_, err := a.Search(ctx, provider.Query{})
			if f := failure(t, err); f.Kind != provider.RateLimited || f.RetryAfter != 2*time.Hour {
				t.Errorf("%+v, want RateLimited for 2h", f)
			}
			s.set(nil, nil)
			if _, err := a.Search(ctx, provider.Query{}); err != nil {
				t.Fatal(err)
			}
			if got := s.paths(); !slices.Equal(got, []string{"/robots.txt", "/robots.txt", "/a"}) {
				t.Errorf("requests %v", got)
			}
		})
	})
	t.Run("one call puts at most 4 requests on the wire", func(t *testing.T) {
		var failed atomic.Bool
		answer := func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/r":
				http.Redirect(w, r, "/2", http.StatusFound)
			case "/e":
				if failed.CompareAndSwap(false, true) {
					w.WriteHeader(http.StatusInternalServerError)
				}
			}
		}
		for _, tc := range []struct {
			name  string
			paths []string
			want  []string
		}{
			{"robots.txt counts", []string{"/1", "/2", "/3", "/4"}, []string{"/robots.txt", "/1", "/2", "/3"}},
			{"a redirect hop counts", []string{"/r", "/3", "/4"}, []string{"/robots.txt", "/r", "/2", "/3"}},
			{"a retry counts", []string{"/e", "/3", "/4"}, []string{"/robots.txt", "/e", "/e", "/3"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					failed.Store(false)
					s := &site{answer: answer}
					ctx := providertest.Serve(t, t.Context(), s, host)
					a := exceptionAdapter(t, tc.paths...)
					_, err := a.Search(ctx, provider.Query{})
					if f := failure(t, err); f.Kind != provider.Permanent {
						t.Errorf("%+v, want the fifth request Permanent", f)
					}
					if got := s.paths(); !slices.Equal(got, tc.want) {
						t.Errorf("requests %v, want %v", got, tc.want)
					}
					if _, err := a.Fetch(ctx, provider.NewRef("/f")); err != nil {
						t.Errorf("the next call: %v", err)
					}
				})
			})
		}
	})
	t.Run("a call's fourth request is answered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &site{}
			ctx := providertest.Serve(t, t.Context(), s, host)
			if _, err := exceptionAdapter(t, "/1", "/2", "/3").Search(ctx, provider.Query{}); err != nil {
				t.Fatal(err)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/1", "/2", "/3"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
		})
	})
	t.Run("a spent call is refused before its robots.txt verdict", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &site{robots: robotsFile("User-agent: *\nDisallow: /private\n")}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := exceptionAdapter(t, "/1", "/2", "/3", "/private/x").Search(ctx, provider.Query{})
			if f := failure(t, err); f.Kind != provider.Permanent || !f.Spent() {
				t.Errorf("%+v, want the cap's refusal", f)
			}
		})
	})
	t.Run("a robots.txt GET cut short by the cap is asked again", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			hops := func(w http.ResponseWriter, r *http.Request) {
				if n, err := strconv.Atoi(r.URL.Path[len("/h"):]); err == nil {
					http.Redirect(w, r, "/h"+strconv.Itoa(n+1), http.StatusFound)
				}
			}
			s := &site{robots: redirectTo("/h1"), answer: hops}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := exceptionAdapter(t, "/a")
			_, err := a.Search(ctx, provider.Query{})
			if f := failure(t, err); f.Kind != provider.Permanent || !f.Spent() {
				t.Errorf("%+v, want the fifth request refused by the cap", f)
			}
			s.set(nil, nil)
			if _, err := a.Search(ctx, provider.Query{}); err != nil {
				t.Fatalf("the next call: %v", err)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/h1", "/h2", "/h3", "/robots.txt", "/a"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
		})
	})
	t.Run("a 403, 429 or 503 backs off an hour after one request", func(t *testing.T) {
		for _, tc := range []struct {
			retryAfter string
			code       int
			want       time.Duration
		}{
			{code: http.StatusForbidden, want: time.Hour},
			{code: http.StatusTooManyRequests, want: time.Hour},
			{code: http.StatusTooManyRequests, retryAfter: "7200", want: 2 * time.Hour},
			{code: http.StatusTooManyRequests, retryAfter: "60", want: time.Hour},
			{code: http.StatusServiceUnavailable, want: time.Hour},
		} {
			t.Run(strconv.Itoa(tc.code)+" "+tc.retryAfter, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := &site{answer: statusWith(tc.code, tc.retryAfter)}
					ctx := providertest.Serve(t, t.Context(), s, host)
					a := exceptionAdapter(t, "/a")
					_, err := a.Search(ctx, provider.Query{})
					if f := failure(t, err); f.Kind != provider.RateLimited || f.RetryAfter != tc.want || f.Status != tc.code || !f.Whole {
						t.Errorf("search: %+v, want RateLimited for %v, Whole", f, tc.want)
					}
					_, err = a.Fetch(ctx, provider.NewRef("/f"))
					if f := failure(t, err); f.Kind != provider.RateLimited || f.RetryAfter != tc.want || !f.Whole {
						t.Errorf("fetch: %+v, want RateLimited for %v, Whole", f, tc.want)
					}
					if got := s.paths(); !slices.Equal(got, []string{"/robots.txt", "/a", "/f"}) {
						t.Errorf("requests %v, want each sent once", got)
					}
				})
			})
		}
	})
	t.Run("a 401 keeps the answer table", func(t *testing.T) {
		s := &site{answer: statusWith(http.StatusUnauthorized, "")}
		ctx := providertest.Serve(t, t.Context(), s, host)
		_, err := exceptionAdapter(t, "/a").Search(ctx, provider.Query{})
		if f := failure(t, err); f.Kind != provider.Auth || f.Whole {
			t.Errorf("%+v, want Auth without Whole", f)
		}
	})
}

// hostSite is site keeping each request's host: robots answers both
// hosts' /robots.txt and every other path answers 200.
type hostSite struct {
	robots http.HandlerFunc
	seen   []string
	mu     sync.Mutex
}

func (s *hostSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r.Host+r.URL.Path)
	s.mu.Unlock()
	if r.URL.Path == "/robots.txt" {
		s.robots(w, r)
	}
}

func (s *hostSite) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// sharedAdapter is provider id's Exception adapter over robots, reaching
// host and other under apiKey, whose Search GETs /a on onHost with apiKey
// in X-Api-Key.
func sharedAdapter(t *testing.T, robots *provider.Robots, id provider.ProviderID, apiKey, onHost string) provider.Adapter {
	t.Helper()
	s := &scripted{search: func(ctx context.Context, c provider.Client, _ provider.Query) ([]provider.Candidate, error) {
		req := request(t, ctx, http.MethodGet, "https://"+onHost+"/a")
		req.Header.Set("X-Api-Key", apiKey)
		_, err := send(c, req)
		return nil, err
	}}
	e := entry(s, []string{host, other}, provider.KeyLogin)
	e.ID, e.Exception = id, true
	a, err := provider.Build(e, providertest.Config(e, provider.Account{APIKey: masked.NewSecret(apiKey)}), robots, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRobotsShared(t *testing.T) {
	type client struct {
		id     provider.ProviderID
		apiKey string
		host   string
	}
	first := client{"scripted", key, host}
	t.Run("a fresh verdict is reused only by the same provider, host and credential", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			next  client
			after time.Duration
			want  []string
		}{
			{"same", first, 0, []string{host + "/robots.txt", host + "/a", host + "/a"}},
			{"a day old", first, 24 * time.Hour, []string{host + "/robots.txt", host + "/a", host + "/robots.txt", host + "/a"}},
			{"another provider", client{"scripted-b", key, host}, 0, []string{host + "/robots.txt", host + "/a", host + "/robots.txt", host + "/a"}},
			{"another host", client{"scripted", key, other}, 0, []string{host + "/robots.txt", host + "/a", other + "/robots.txt", other + "/a"}},
			{"another credential", client{"scripted", "other-KEY", host}, 0, []string{host + "/robots.txt", host + "/a", host + "/robots.txt", host + "/a"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := &hostSite{robots: robotsFile("User-agent: *\nDisallow: /private\n")}
					ctx := providertest.Serve(t, t.Context(), s, host, other)
					robots := new(provider.Robots)
					for i, c := range []client{first, tc.next} {
						if i > 0 {
							time.Sleep(tc.after)
						}
						if _, err := sharedAdapter(t, robots, c.id, c.apiKey, c.host).Search(ctx, provider.Query{}); err != nil {
							t.Fatal(err)
						}
					}
					if got := s.requests(); !slices.Equal(got, tc.want) {
						t.Errorf("requests %v, want %v", got, tc.want)
					}
				})
			})
		}
	})
	t.Run("a refusal holds every credential of the provider and host", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &hostSite{robots: statusWith(http.StatusServiceUnavailable, "")}
			ctx := providertest.Serve(t, t.Context(), s, host, other)
			robots := new(provider.Robots)
			for _, c := range []client{first, {"scripted", "other-KEY", host}, {"scripted-b", key, host}} {
				_, err := sharedAdapter(t, robots, c.id, c.apiKey, c.host).Search(ctx, provider.Query{})
				if f := failure(t, err); f.Kind != provider.RateLimited || f.RetryAfter <= 0 || f.RetryAfter > time.Hour {
					t.Errorf("%v: %+v, want the hour's hold", c, f)
				}
			}
			if got, want := s.requests(), []string{host + "/robots.txt", host + "/robots.txt"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want one robots.txt GET for each provider", got)
			}
		})
	})
	t.Run("a refusal's message carries no credential's text", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &hostSite{robots: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/%zz"+key)
				w.WriteHeader(http.StatusFound)
			}}
			ctx := providertest.Serve(t, t.Context(), s, host, other)
			robots := new(provider.Robots)
			for _, c := range []client{first, {"scripted", "other-KEY", host}} {
				_, err := sharedAdapter(t, robots, c.id, c.apiKey, c.host).Search(ctx, provider.Query{})
				if f := failure(t, err); f.Kind != provider.RateLimited || strings.Contains(f.Error(), key) {
					t.Errorf("%v: %v, want the hold naming no key", c, f)
				}
			}
		})
	})
	t.Run("each credential keeps its own rules", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &hostSite{robots: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Api-Key") == "other-KEY" {
					_, _ = w.Write([]byte("User-agent: *\nDisallow: /a\n"))
				}
			}}
			ctx := providertest.Serve(t, t.Context(), s, host, other)
			robots := new(provider.Robots)
			for _, c := range []struct {
				apiKey  string
				refused bool
			}{{key, false}, {"other-KEY", true}, {key, false}} {
				_, err := sharedAdapter(t, robots, "scripted", c.apiKey, host).Search(ctx, provider.Query{})
				if refused := err != nil && failure(t, err).Kind == provider.Permanent; refused != c.refused || !refused && err != nil {
					t.Errorf("%s: %v, want refused %v", c.apiKey, err, c.refused)
				}
			}
			if got, want := s.requests(), []string{host + "/robots.txt", host + "/a", host + "/robots.txt", host + "/a"}; !slices.Equal(got, want) {
				t.Errorf("requests %v, want %v", got, want)
			}
		})
	})
	t.Run("a refusal forgets every credential's verdict", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var down atomic.Bool
			s := &hostSite{robots: func(w http.ResponseWriter, _ *http.Request) {
				if down.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}}
			ctx := providertest.Serve(t, t.Context(), s, host, other)
			robots := new(provider.Robots)
			search := func(apiKey string) error {
				_, err := sharedAdapter(t, robots, "scripted", apiKey, host).Search(ctx, provider.Query{})
				return err
			}
			if err := search(key); err != nil {
				t.Fatal(err)
			}
			down.Store(true)
			if err := search("other-KEY"); err == nil {
				t.Fatal("the 503 held nothing")
			}
			down.Store(false)
			time.Sleep(robotsHold)
			if err := search(key); err != nil {
				t.Fatal(err)
			}
			if n := robotsGETs(s); n != 3 {
				t.Errorf("%d robots.txt GETs, want the first credential to ask again after the hold", n)
			}
		})
	})
	t.Run("a host keeps the four most recently used credentials' verdicts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var limited atomic.Bool
			s := &hostSite{robots: func(w http.ResponseWriter, _ *http.Request) {
				if limited.Load() {
					w.WriteHeader(http.StatusTooManyRequests)
				}
			}}
			ctx := providertest.Serve(t, t.Context(), s, host, other)
			robots := new(provider.Robots)
			for i, step := range []struct {
				apiKey string
				asks   int
			}{
				{"k1", 1},
				{"k2", 1},
				{"k3", 1},
				{"k4", 1},
				{"k1", 0}, // most recently used again: k1 k4 k3 k2
				{"k5", 1}, // evicts k2
				{"k1", 0},
				{"k2", 1}, // evicted, asks again and evicts k3: k2 k1 k5 k4
				{"k6", 1}, // a 429 keeps nothing, so k4 stays
				{"k4", 0},
			} {
				limited.Store(step.apiKey == "k6")
				before := robotsGETs(s)
				_, err := sharedAdapter(t, robots, "scripted", step.apiKey, host).Search(ctx, provider.Query{})
				if (err != nil) != (step.apiKey == "k6") {
					t.Fatalf("step %d (%s): %v", i, step.apiKey, err)
				}
				if n := robotsGETs(s) - before; n != step.asks {
					t.Errorf("step %d (%s): %d robots.txt GETs, want %d", i, step.apiKey, n, step.asks)
				}
			}
		})
	})
}

// robotsHold is the hold a robots.txt 5xx takes, and a minute more.
const robotsHold = time.Hour + time.Minute

func robotsGETs(s *hostSite) int {
	n := 0
	for _, r := range s.requests() {
		if strings.HasSuffix(r, "/robots.txt") {
			n++
		}
	}
	return n
}
