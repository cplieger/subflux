package animemap

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cplieger/animap/mapread"
)

// TestFailureNamesNoURL: whether an asset behind a signed query answers a
// status, is refused for a redirect or drops the connection, neither the
// refresher's error nor the refresh's log names a URL.
func TestFailureNamesNoURL(t *testing.T) {
	onAsset := func(f func(http.ResponseWriter)) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if r.Host == assetHost && strings.HasSuffix(r.URL.Path, "/"+mapread.AssetName) {
				f(w)
				return true
			}
			return false
		}
	}
	tests := map[string]func(http.ResponseWriter, *http.Request) bool{
		"a status": onAsset(func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }),
		"a refused redirect": onAsset(func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://elsewhere.example/animap.json?sig="+marker)
			w.WriteHeader(http.StatusFound)
		}),
		"a dropped connection": onAsset(func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}),
	}
	for name, answer := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logs := textLogs(t)
				g := newFake(t)
				g.setAnswer(answer)
				ctx, c := serve(t, g)
				_, _, out, err := refresher(c).Refresh(ctx, mapread.Held{})
				if err == nil || out == mapread.Loaded {
					t.Fatalf("Refresh: %v, %v; want a failure", out, err)
				}
				if s := err.Error(); strings.Contains(s, "://") || strings.Contains(s, marker) {
					t.Errorf("Refresh's error %q names a URL", s)
				}
				if se, ok := errors.AsType[*mapread.StatusError](err); ok && se.URL != "" {
					t.Errorf("Refresh's *StatusError holds URL %q", se.URL)
				}
				m := New()
				if x := m.Index(ctx, c); x != nil {
					t.Fatalf("Index = %v, want no index", x)
				}
				if got := logs.String(); !strings.Contains(got, "anime map refresh failed") || strings.Contains(got, marker) || strings.Contains(got, "://") {
					t.Errorf("logs %q, want the failure and no URL", got)
				}
			})
		})
	}
}
