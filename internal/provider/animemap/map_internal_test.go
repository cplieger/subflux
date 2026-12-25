package animemap

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/provider"
)

// hang holds every request until its context ends.
func hang(_ http.ResponseWriter, r *http.Request) bool {
	<-r.Context().Done()
	return true
}

// TestRefreshPanicFailsTheAttempt: a panic in a refresh ends that refresh
// as a failed one, its flight closed and its cause the panic's type, and
// no log line or alert holds the panic's value.
func TestRefreshPanicFailsTheAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := textLogs(t)
		ctx, c := serve(t, newFake(t))
		prev := build
		build = func(*mapread.Fetched) (*mapread.Index, error) {
			panic(errors.New("GET https://" + assetHost + "/?sig=" + marker))
		}
		t.Cleanup(func() { build = prev })
		m := New()
		if x := m.Index(ctx, c); x != nil {
			t.Fatalf("Index = %v, want no index", x)
		}
		m.mu.Lock()
		flight := m.flight
		m.mu.Unlock()
		if flight != nil {
			t.Error("the panicked refresh left its flight open")
		}
		if !strings.Contains(logs.String(), "panic_type=*errors.errorString") {
			t.Errorf("logs %q, want the panic's type", logs.String())
		}
		if strings.Contains(logs.String(), marker) {
			t.Errorf("logs %q hold the panic value", logs.String())
		}
	})
}

// index is m's index after one Index call over c, and whether there is none.
func index(ctx context.Context, m *Map, c provider.Client) (x *mapread.Index, failing bool) {
	x = m.Index(ctx, c)
	return x, x == nil
}

// TestRefusedTagNotDownloadedAgain: a tag refused for its content is not
// downloaded again while it stays the latest, and a newer tag is.
func TestRefusedTagNotDownloadedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := textLogs(t)
		g := newFake(t)
		g.publish(first, release{body: validDoc(t), sidecar: strings.Repeat("0", 64) + "  animap.json\n"})
		ctx, c := serve(t, g)
		m := New()
		if x, failing := index(ctx, m, c); x != nil || !failing {
			t.Fatalf("index %v, failing %v; want no index from a checksum refusal", x, failing)
		}
		for range 4 {
			time.Sleep(holdOff)
			m.Index(ctx, c)
		}
		if g.count("/latest") != 5 || g.count(onAssetHost(mapread.AssetName)) != 1 || g.count("/tags/"+first) != 1 {
			t.Errorf("%d latest, %d record and %d document requests; want a latest per hold-off and one download",
				g.count("/latest"), g.count("/tags/"+first), g.count(onAssetHost(mapread.AssetName)))
		}
		if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "tag="+first) {
			t.Errorf("logs %q; want one WARN naming the refused tag", logs.String())
		}
		const next = "v2026.11.02"
		g.publish(next, release{body: validDoc(t)})
		time.Sleep(holdOff)
		if x, failing := index(ctx, m, c); x == nil || failing {
			t.Errorf("index %v, failing %v; want the newer tag indexed", x, failing)
		}
		if m.held.Tag != next {
			t.Errorf("held %q, want %q", m.held.Tag, next)
		}
	})
}

// TestProvenanceRefused: a release whose record names another author is
// refused at its record, which is asked once and never again while that tag
// is the latest; no asset is downloaded.
func TestProvenanceRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := textLogs(t)
		g := newFake(t)
		g.publish(first, release{body: validDoc(t), author: "someone"})
		ctx, c := serve(t, g)
		m := New()
		if x, failing := index(ctx, m, c); x != nil || !failing {
			t.Fatalf("index %v, failing %v; want no index", x, failing)
		}
		time.Sleep(holdOff)
		m.Index(ctx, c)
		if g.count("/tags/"+first) != 1 || g.count(onAssetHost(mapread.SidecarName)) != 0 || g.count(onAssetHost(mapread.AssetName)) != 0 {
			t.Errorf("%d record, %d sidecar and %d document requests; want the record once and no asset",
				g.count("/tags/"+first), g.count(onAssetHost(mapread.SidecarName)), g.count(onAssetHost(mapread.AssetName)))
		}
		for _, want := range []string{"class=permanent", "err=\"the release record does not show that a workflow in animap's repository made it\""} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("logs %q; want %s", logs.String(), want)
			}
		}
	})
}

// TestRefreshRetryRule: an asset answer is retried within one refresh as
// mapread's rule says, 3 tries for a 5xx it calls transient and one for a
// rate limit or a status that repeats; none refuses the tag, so the next
// refresh after the hold-off downloads it again.
func TestRefreshRetryRule(t *testing.T) {
	for code, tries := range map[int]int{
		http.StatusServiceUnavailable: 3, http.StatusBadGateway: 3, http.StatusInternalServerError: 3,
		http.StatusTooManyRequests: 1, http.StatusNotImplemented: 1, http.StatusNotFound: 1,
	} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logs := textLogs(t)
				g := newFake(t)
				g.setAnswer(func(w http.ResponseWriter, r *http.Request) bool {
					if r.Host != assetHost || !strings.HasSuffix(r.URL.Path, "/"+mapread.AssetName) {
						return false
					}
					w.WriteHeader(code)
					return true
				})
				ctx, c := serve(t, g)
				m := New()
				if x, failing := index(ctx, m, c); x != nil || !failing {
					t.Fatalf("index %v, failing %v; want no index", x, failing)
				}
				if n := g.count(onAssetHost(mapread.AssetName)); n != tries {
					t.Errorf("%d document requests, want %d", n, tries)
				}
				if !strings.Contains(logs.String(), "class=transient") {
					t.Errorf("logs %q; want a transient failure", logs.String())
				}
				g.setAnswer(nil)
				time.Sleep(holdOff)
				if x, _ := index(ctx, m, c); x == nil {
					t.Error("the tag was not downloaded again after the hold-off")
				}
			})
		})
	}
}

// TestRefusalWarnsInAStreak: a streak of failed refreshes logs one WARN, and
// a tag refused during it logs its own.
func TestRefusalWarnsInAStreak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := textLogs(t)
		g := newFake(t)
		g.setAnswer(func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusBadGateway)
			return true
		})
		ctx, c := serve(t, g)
		m := New()
		for range 2 {
			m.Index(ctx, c)
			time.Sleep(holdOff)
		}
		g.setAnswer(nil)
		g.publish(first, release{body: []byte(`{"hello":"world"}`)})
		m.Index(ctx, c)
		if n := strings.Count(logs.String(), "level=WARN"); n != 2 || !strings.Contains(logs.String(), "tag="+first) {
			t.Errorf("logs %q; want one WARN for the streak and one for the refused tag", logs.String())
		}
	})
}
