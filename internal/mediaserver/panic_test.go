package mediaserver_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/status"
)

// TestAdapterPanicFailsTheCall pins that a panic in a server adapter's call
// fails that call, raising the server's alert as any failure does, and that
// neither the error, the alert nor a log holds the panic's value.
func TestAdapterPanicFailsTheCall(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	log, rec := capture.New()
	capture.SwapDefault(t, log)
	boom := func() { panic(errors.New("GET http://plex:32400/?X-Plex-Token=" + marker)) }
	st := newStore(t)
	ad := &fake{
		refresh: func(context.Context, mediaserver.Target) error { boom(); return nil },
		labels:  func(context.Context, mediaserver.Target) ([]mediaserver.Label, error) { boom(); return nil, nil },
	}
	s := newSet(t, st, map[string]*fake{"plex": ad}, cfg("plex", "http://plex"))
	errs := map[string]error{"refresh": s.Refresh(t.Context(), "plex", localMovie)}
	labels, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(labels) != 1 || labels[0].Err == "" || strings.Contains(labels[0].Err, marker) {
		t.Errorf("Labels = %+v, %v; want the server failed without the panic value", labels, err)
	}
	for name, err := range errs {
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("%s: %v, want a failure without the panic value", name, err)
		}
	}
	if text, ok := alert(st, "plex"); !ok || strings.Contains(text, marker) {
		t.Errorf("alert %q raised %v, want it raised without the panic value", text, ok)
	}
	ad.folders = func(context.Context) ([]mediaserver.Folder, error) { boom(); return nil, nil }
	if err := s.Ping(t.Context(), "plex"); err == nil || strings.Contains(err.Error(), marker) {
		t.Errorf("ping: %v, want a failure without the panic value", err)
	}
	if text, ok := alert(st, "plex"); !ok || text != status.StateUnreachable {
		t.Errorf("alert %q raised %v, want the failed read", text, ok)
	}
	if v, ok := rec.AttrValue("a media server adapter panicked", "panic_type"); !ok || v != "*errors.errorString" {
		t.Errorf("panic_type = %q, %v; want the logged panic's type", v, ok)
	}
	for _, r := range rec.Records() {
		r.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), marker) {
				t.Errorf("%s: %s=%s holds the panic value", r.Message, a.Key, a.Value)
			}
			return true
		})
	}
}
