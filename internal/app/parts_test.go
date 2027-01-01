package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/status"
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

// TestHungSettingsNamed: when putting saved settings in force does not end, the ops port
// says so, and it is well again once that has ended.
func TestHungSettingsNamed(t *testing.T) {
	hold := make(chan struct{})
	fake := sourcetest.NewFake(&sourcetest.Library{}, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}})
	kind := sourcetest.FakeKind("fake", fake)
	kind.New = func(_ mediasource.Config, d mediasource.Deps) (mediasource.Adapter, error) {
		if d.Logger != nil {
			<-hold
		}
		return fake, nil
	}
	shorten(t, &sourceKinds, []mediasource.AdapterKind{kind})
	shorten(t, &enforceLease, 100*time.Millisecond)
	shorten(t, &partsTick, 20*time.Millisecond)
	e, _ := newEnforcer(t)
	serving := health.NewStatus()
	serving.Set(true)
	cfg := &Config{HTTPSAddr: "127.0.0.1:0", PlainAddr: "127.0.0.1:0", OpsAddr: "127.0.0.1:0"}
	certs := testCerts(t, t.TempDir(), &accounts.Reach{})
	said, err := newConditionLog(e.alerts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ports, watched, err := openPorts(ctx, cfg, certs, obs.New(), &process{health: serving, stores: e.stores}, e, &backup.Runner{}, said)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	running := []func(context.Context) error{
		e.run, watched.run,
		func(ctx context.Context) error { return httpserver.RunWithOps(ctx, ports.ops) },
		func(ctx context.Context) error { return logConditions(ctx, e.alerts, said) },
	}
	ended := make(chan error, len(running))
	for _, run := range running {
		go func() { ended <- run(ctx) }()
	}
	defer func() {
		cancel()
		for range running {
			if err := <-ended; err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}
		if err := errors.Join(ports.https.Close(), ports.plain.Close()); err != nil {
			t.Error(err)
		}
	}()
	want := func(code int, says string) {
		t.Helper()
		var last string
		if !eventually(func() bool {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ports.ops.Addr().String()+"/healthz", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
			if err != nil {
				last = err.Error()
				return false
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			last = resp.Status + " " + string(body)
			return resp.StatusCode == code && strings.Contains(string(body), says)
		}) {
			t.Errorf("/healthz = %s, want %d with %q", last, code, says)
		}
	}
	want(http.StatusOK, "")
	addSource(t, e.stores.library, "films", "fake", "http://films")
	want(http.StatusServiceUnavailable, "putting the settings in force")
	close(hold)
	want(http.StatusOK, "")

	e.alerts.Report(status.CodeMediaFolder, "", true, nil)
	want(http.StatusServiceUnavailable, `"reasons":["media_folder: `)
	e.alerts.Report(status.CodeMediaFolder, "", false, nil)
	want(http.StatusOK, "")
}
