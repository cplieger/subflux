package panicguard_test

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/panicguard"
)

func TestRunKeepsTheValueOut(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	log, rec := capture.New()
	want := errors.New("the call's own error")
	if err := panicguard.Run(log, "it panicked", func() error { return want }); err != want {
		t.Errorf("Run = %v, want the call's own error", err)
	}
	err := panicguard.Run(log, "it panicked", func() error { panic(errors.New("GET /?apikey=" + marker)) }, "source", "sonarr")
	if !errors.Is(err, panicguard.ErrPanicked) || err.Error() != "an unexpected panic" {
		t.Errorf("Run = %v, want ErrPanicked, without the panic's type", err)
	}
	if v, ok := rec.AttrValue("it panicked", "source"); !ok || v != "sonarr" {
		t.Errorf("source = %q, %v; want the caller's attribute", v, ok)
	}
	if v, ok := rec.AttrValue("it panicked", "panic_type"); !ok || v != "*errors.errorString" {
		t.Errorf("panic_type = %q, %v; want the panic's type", v, ok)
	}
	if v, ok := rec.AttrValue("it panicked", "stack"); !ok || !strings.Contains(v, "panicguard_test.go") {
		t.Errorf("stack = %q, want the panicking frame's position", v)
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
