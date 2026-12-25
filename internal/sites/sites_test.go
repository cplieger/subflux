package sites

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

const host = "api.invented.test"

var quiet = slog.New(slog.DiscardHandler)

// kept is the memory of the paces, as text, so that nothing is shared.
type kept map[string]string

func (k kept) Pace(_ context.Context, name string) (site.State, error) {
	var s site.State
	if k[name] != "" {
		return s, json.Unmarshal([]byte(k[name]), &s)
	}
	return s, nil
}

func (k kept) SetPace(_ context.Context, name string, s *site.State) error {
	b, err := json.Marshal(s)
	k[name] = string(b)
	return err
}

// asker asks its host once for each search.
type asker struct{ c provider.Client }

func (a asker) Search(ctx context.Context, _ provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // as the interface has it
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/", http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := a.c.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	_, err = provider.ReadAll(resp, 1<<20)
	return nil, err
}

func (asker) Fetch(context.Context, provider.Ref) ([]byte, error) { return nil, nil }

func TestAPaceForEachSite(t *testing.T) {
	refused := func(body []byte) error {
		if string(body) == `{"no":true}` {
			return provider.Fail(provider.Auth, errtext.Say("no"))
		}
		return nil
	}
	key := formschema.Schema{Fields: []formschema.Field{{Key: "key", Label: "Key", Kind: formschema.Secret, Required: true}}}
	for _, c := range []struct {
		name   string
		entry  func(*provider.Entry)
		status int
		body   string
		asked  int32 // how often in ten searches
		code   string
	}{
		{"it answers", func(*provider.Entry) {}, 200, `{}`, 10, ""},
		{"a refused key", func(e *provider.Entry) { e.Schema = key }, 401, "", 3, site.Stopped},
		{"a refused key as 403", func(e *provider.Entry) { e.Schema = key }, 403, "", 3, site.Stopped},
		{"a refused key in an answer that says 200", func(e *provider.Entry) { e.Schema, e.Says = key, refused }, 200, `{"no":true}`, 3, site.Stopped},
		{"one that locks accounts", func(e *provider.Entry) { e.Schema, e.Says, e.LocksAccounts = key, refused, true }, 200, `{"no":true}`, 1, site.Stopped},
		{"it has no key to refuse", func(*provider.Entry) {}, 403, "", 10, ""},
		{"a page that says no", func(e *provider.Entry) { e.Exception = true }, 503, "", 1, site.Waits},
		{"too many", func(*provider.Entry) {}, 429, "", 1, site.Waits},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var asked atomic.Int32
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/robots.txt" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					asked.Add(1)
					if c.status == http.StatusTooManyRequests {
						w.Header().Set("Retry-After", "7200")
					}
					w.WriteHeader(c.status)
					_, _ = w.Write([]byte(c.body))
				}), host)
				e := invented.Entry("one", "fr")
				e.Hosts = []string{host}
				e.New = func(c provider.Client, _ formschema.Values) (provider.Adapter, error) { return asker{c}, nil }
				c.entry(&e)
				values := ""
				if len(e.Schema.Fields) > 0 {
					values = "key: secret"
				}
				memory := kept{}
				start := func(keyID string) *Site {
					set, err := Open(ctx, []provider.Entry{e}, []Setting{{Config: providertest.Config(t, e, values), KeyID: keyID}}, NewPaces(memory, quiet), new(provider.Robots), nil)
					if err != nil {
						t.Fatal(err)
					}
					return &set.List[0]
				}
				s := start("1")
				var err error
				for range 10 {
					_, err = s.Search(ctx, provider.Query{})
				}
				f, _ := errors.AsType[*provider.Failure](err)
				if got := asked.Load(); got != c.asked {
					t.Errorf("asked %d times, want %d", got, c.asked)
				}
				if c.code == "" {
					return
				}
				if f == nil || f.Paused == nil || f.Paused.Code != c.code {
					t.Fatalf("%v, want %s", err, c.code)
				}
				time.Sleep(time.Minute) // the count is saved within seconds
				synctest.Wait()

				// A restart forgets none of it, another key does.
				if _, err = start("1").Search(ctx, provider.Query{}); asked.Load() != c.asked {
					t.Errorf("after a restart it was asked again: %v", err)
				}
				if _, err = start("2").Search(ctx, provider.Query{}); c.code == site.Stopped && asked.Load() != c.asked+1 {
					t.Errorf("with another key it was not asked: %v", err)
				}
			})
		})
	}
}

func TestEverySiteOpens(t *testing.T) {
	for _, e := range Table() {
		if e.ID == "" || len(e.Hosts) == 0 || e.New == nil {
			t.Errorf("%q is not whole", e.ID)
		}
	}
	if _, err := Open(t.Context(), Table(), []Setting{{ID: "none", Enabled: true}}, NewPaces(kept{}, quiet), new(provider.Robots), nil); err == nil {
		t.Error("a site nobody knows was opened")
	}
	set, err := Open(t.Context(), Table(), []Setting{{ID: "gestdown"}}, NewPaces(kept{}, quiet), new(provider.Robots), nil)
	if err != nil || len(set.List) != 0 {
		t.Errorf("one that is switched off: %+v, %v", set, err)
	}
	if err := set.Close(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestASiteHasOnePaceForAllSettings(t *testing.T) {
	paces := NewPaces(kept{}, quiet)
	e := invented.Entry("one", "fr")
	e.Hosts = []string{host}
	e.New = func(c provider.Client, _ formschema.Values) (provider.Adapter, error) { return asker{c}, nil }
	open := func(keyID string) *site.Site {
		set, err := Open(t.Context(), []provider.Entry{e}, []Setting{{Config: providertest.Config(t, e, ""), KeyID: keyID}}, paces, new(provider.Robots), nil)
		if err != nil {
			t.Fatal(err)
		}
		return set.List[0].pace
	}
	first := open("1")
	turn, err := first.Enter(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	turn.End(site.Answer{Kind: site.TooMany, Wait: time.Hour})
	if again := open("1"); again != first || again.State().Until.IsZero() {
		t.Errorf("another setting made another pace: %+v", again.State())
	}
	if again := open("2"); again != first {
		t.Error("another key made another pace")
	}
}
