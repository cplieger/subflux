package search_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// tester is an idle adapter whose Test answers err.
type tester struct {
	idle
	err   error
	calls *int
}

// closingTester is a tester that counts its closes, each after a test.
type closingTester struct {
	tester
	closes int
}

func (a *closingTester) Close(context.Context) error {
	if *a.calls > a.closes {
		a.closes++
	}
	return nil
}

func (a tester) Test(context.Context) error {
	*a.calls++
	return a.err
}

// testedEntry is a credentialed entry whose adapter tests with err.
func testedEntry(err error, calls *int) provider.Entry {
	e := testEntry("tested")
	e.Languages = language.MustProviderMap(provider.WirePairs("en", "en"))
	e.Login = provider.KeyLogin
	e.New = func(provider.Client, provider.Account) provider.Adapter {
		return tester{err: err, calls: calls}
	}
	return e
}

// failingVerify fingerprints a credential as itself and cannot verify one.
type failingVerify struct{ plainHasher }

func (failingVerify) Verify(context.Context, string, string) (bool, error) {
	return false, errors.New("hasher busy")
}

func tried(ctx context.Context, f *providercalls.Funnel, e provider.Entry, cfg provider.Config) (ok bool, message string, err error) { //nolint:gocritic // as Test takes it
	got, err := search.Test(ctx, f, e, cfg)
	return got.Fault == 0 && err == nil, got.Message, err
}

func TestTestAnswers(t *testing.T) {
	t.Parallel()
	type want struct {
		message string
		ok      bool
		err     bool
	}
	cases := []struct {
		arrange func(t *testing.T, r *rig, f *providercalls.Funnel, e provider.Entry, cfg provider.Config)
		testErr error
		name    string
		want    want
	}{
		{name: "passes", want: want{ok: true, message: "connected"}},
		{name: "rejected", testErr: &provider.Failure{Kind: provider.Auth, Msg: errtext.Say("401")}, want: want{message: "the credentials were rejected"}},
		{name: "unreachable", testErr: &provider.Failure{Kind: provider.Transient, Msg: errtext.Say("dial refused")}, want: want{message: "could not reach the service: dial refused"}},
		{
			name: "rate paused", testErr: &provider.Failure{Kind: provider.RateLimited, Msg: errtext.Say("slow"), RetryAfter: time.Hour},
			arrange: func(t *testing.T, _ *rig, f *providercalls.Funnel, e provider.Entry, cfg provider.Config) {
				if _, _, err := tried(t.Context(), f, e, cfg); err != nil {
					t.Fatal(err)
				}
			}, want: want{message: "rate limited until "},
		},
		{name: "re-enabled", arrange: func(t *testing.T, r *rig, _ *providercalls.Funnel, _ provider.Entry, _ provider.Config) {
			disable(t, r)
		}, want: want{ok: true, message: "re-enabled"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				calls := 0
				e := testedEntry(c.testErr, &calls)
				cfg := providertest.Config(e, provider.Account{APIKey: masked.NewSecret("k")})
				if c.arrange != nil {
					c.arrange(t, r, r.funnel, e, cfg)
				}
				ok, msg, err := tried(t.Context(), r.funnel, e, cfg)
				if ok != c.want.ok || !strings.HasPrefix(msg, c.want.message) || (err != nil) != c.want.err {
					t.Errorf("Test = %v, %q, %v; want %v, %q", ok, msg, err, c.want.ok, c.want.message)
				}
			})
		})
	}
	t.Run("closes its adapter", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			calls := 0
			a := &closingTester{}
			a.calls = &calls
			e := testedEntry(nil, &calls)
			e.New = func(provider.Client, provider.Account) provider.Adapter { return a }
			if ok, _, err := tried(t.Context(), r.funnel, e, providertest.Config(e, provider.Account{APIKey: masked.NewSecret("k")})); !ok || err != nil {
				t.Fatalf("Test = %v, %v", ok, err)
			}
			if calls != 1 || a.closes != 1 {
				t.Errorf("tested %d times, closed %d times; want once each, the close after the test", calls, a.closes)
			}
		})
	})
	t.Run("no tester", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			e := testEntry("plain")
			ok, msg, err := tried(t.Context(), r.funnel, e, providertest.Config(e, provider.Account{}))
			if !ok || msg != "no credentials to check" || err != nil {
				t.Errorf("Test = %v, %q, %v; want true, no credentials to check", ok, msg, err)
			}
		})
	})
	t.Run("verify busy", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			disable(t, r)
			calls := 0
			e := testedEntry(nil, &calls)
			f := providercalls.NewFunnel(r.db, failingVerify{}, r.st, nil)
			ok, _, err := tried(t.Context(), f, e, providertest.Config(e, provider.Account{APIKey: masked.NewSecret("k")}))
			if ok || err == nil {
				t.Errorf("Test = %v, %v; want subflux's own failure as err", ok, err)
			}
		})
	})
	t.Run("never the live engine", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			p := r.provider("p", "en")
			r.engine()
			calls := 0
			e := testedEntry(nil, &calls)
			if _, _, err := tried(t.Context(), r.funnel, e, providertest.Config(e, provider.Account{APIKey: masked.NewSecret("k")})); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || p.calls() != 0 {
				t.Errorf("Test called the tester %d times and the engine's provider %d, want 1 and 0", calls, p.calls())
			}
		})
	})
}

// disable stores a disable record for the tested entry's credential k.
func disable(t *testing.T, r *rig) {
	t.Helper()
	if err := r.db.PutCredentialDisable(t.Context(), statedb.CredentialDisable{At: time.Now(), Provider: "tested", Fingerprint: keyenc.Join("", "", "k"), Reason: "refused"}); err != nil {
		t.Fatal(err)
	}
}

// probing is an adapter whose Test GETs /test through its Client.
type probing struct {
	idle
	c provider.Client
}

func (a probing) Test(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example.test/test", http.NoBody)
	if err != nil {
		return err
	}
	resp, err := a.c.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// robotsDown serves api.example.test, its robots.txt answering 503, and
// counts the robots.txt GETs and every other request.
func robotsDown(t *testing.T) (ctx context.Context, robots, pages *atomic.Int32) {
	t.Helper()
	robots, pages = new(atomic.Int32), new(atomic.Int32)
	ctx = providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/robots.txt" {
			robots.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		pages.Add(1)
	}), "api.example.test")
	return ctx, robots, pages
}

// heldByFetch runs inst's scan on an engine over r whose exception
// provider p fetches through its Client, so the fetch meets robotsDown's
// 503 and the host is held for the hour.
func heldByFetch(t *testing.T, ctx context.Context, r *rig) (p *scripted, inst statedb.InstanceID) {
	t.Helper()
	p = r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
	r.entries[0].Exception = true
	p.onFetch = func(ctx context.Context) error { return p.get(ctx, "https://api.example.test/sub") }
	inst = r.seed(show, nil, ep1)[0]
	r.script(alignedAs(t, timing.Verified))
	if err := r.runCtx(ctx, inst, statedb.Scan); err != nil {
		t.Fatal(err)
	}
	return p, inst
}

// searchThrough makes p's Search GET /search through its Client and
// returns the error the last one met.
func searchThrough(p *scripted) func() error {
	var (
		mu   sync.Mutex
		last error
	)
	p.mu.Lock()
	p.onSearch = func(ctx context.Context) error {
		err := p.get(ctx, "https://api.example.test/search")
		mu.Lock()
		last = err
		mu.Unlock()
		return err
	}
	p.mu.Unlock()
	return func() error {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
}

func TestRobotsHoldOutlivesAdapter(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		ctx, robots, pages := robotsDown(t)
		p, inst := heldByFetch(t, ctx, r)
		if n := robots.Load(); n != 1 {
			t.Fatalf("the fetch sent %d robots.txt GETs, want 1", n)
		}
		e := r.entries[0]
		e.New = func(c provider.Client, _ provider.Account) provider.Adapter { return probing{c: c} }
		ok, msg, err := tried(ctx, r.funnel, e, r.cfgs[0])
		if ok || err != nil || !strings.Contains(msg, "robots.txt answered 503") {
			t.Errorf("Test = %v, %q, %v; want the host's hold", ok, msg, err)
		}
		searched := searchThrough(p)
		time.Sleep(time.Minute)
		if err := search.RunFor(ctx, r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Fatal(err)
		}
		if f, ok := errors.AsType[*provider.Failure](searched()); !ok || f.Kind != provider.RateLimited || f.RetryAfter > time.Hour {
			t.Errorf("the rebuilt engine's search met %v, want the host's hold", searched())
		}
		if r, p := robots.Load(), pages.Load(); r != 1 || p != 0 {
			t.Errorf("%d robots.txt GETs and %d other requests in the hour, want 1 and 0", r, p)
		}
	})
}

func TestDraftHoldOutlivesUnrelatedSave(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		ctx, robots, pages := robotsDown(t)
		p := r.provider("p", "en").answer(nil, cand(1, "en"))
		r.entries[0].Exception = true
		inst := r.seed(show, nil, ep1)[0]
		e := r.entries[0]
		e.New = func(c provider.Client, _ provider.Account) provider.Adapter { return probing{c: c} }
		if ok, msg, err := tried(ctx, r.funnel, e, r.cfgs[0]); ok || err != nil || !strings.Contains(msg, "robots.txt answered 503") {
			t.Fatalf("Test = %v, %q, %v; want the host's hold", ok, msg, err)
		}
		draft := r.cfgs
		r.cfgs = nil
		r.engine()
		r.cfgs = draft
		searched := searchThrough(p)
		time.Sleep(time.Minute)
		if err := search.RunFor(ctx, r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Fatal(err)
		}
		if f, ok := errors.AsType[*provider.Failure](searched()); !ok || f.Kind != provider.RateLimited {
			t.Errorf("the added provider's search met %v, want the host's hold", searched())
		}
		if r, p := robots.Load(), pages.Load(); r != 1 || p != 0 {
			t.Errorf("%d robots.txt GETs and %d other requests in the hour, want 1 and 0", r, p)
		}
	})
}
