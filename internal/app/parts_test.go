package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/obs"
)

// TestPartsNamed: /healthz names the part that has stopped, and answers well again once
// it turns. /readyz stays as it is, so the page stays reachable.
func TestPartsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hung atomic.Bool
		p, err := newParts(
			part{id: "one", reason: "the first part has stopped", late: hung.Load},
			part{id: "two", reason: "the second part has stopped", late: func() bool { return false }},
		)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()
		serving := health.NewStatus()
		serving.Set(true)
		routes := opsConfig("", obs.New(), nil, servingCheck(serving), p.checks()...)
		ask := func(h http.Handler) (int, string) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
			return w.Code, w.Body.String()
		}
		for _, step := range []struct {
			hung bool
			code int
			says string
		}{{false, 200, ""}, {true, 503, "the first part has stopped"}, {false, 200, ""}} {
			hung.Store(step.hung)
			time.Sleep(5 * time.Minute)
			synctest.Wait()
			code, body := ask(routes.Healthz)
			if code != step.code || !strings.Contains(body, step.says) || strings.Contains(body, "the second") {
				t.Errorf("hung %v: /healthz = %d %q, want %d with %q", step.hung, code, body, step.code, step.says)
			}
			if code, body := ask(routes.Readyz); code != http.StatusOK {
				t.Errorf("hung %v: /readyz = %d %q", step.hung, code, body)
			}
		}
		cancel()
		if err := <-done; err != nil && ctx.Err() == nil {
			t.Error(err)
		}
	})
}
