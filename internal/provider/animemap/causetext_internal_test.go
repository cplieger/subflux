package animemap

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/animap/mapread"
)

// TestFailureNamesNoURL: a refused release whose answer URL carries a
// signed asset query fails the refresh, and both the entry's alert and the
// refresh's log name the status and not the URL.
func TestFailureNamesNoURL(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	m := New()
	var text string
	var active bool
	m.Report("animetosho", func(s string, a bool) { text, active = s, a })
	m.flight, m.cancel = make(chan struct{}), func() {}
	se := &mapread.StatusError{URL: "https://release-assets.githubusercontent.com/x?sig=MARKER", Code: 404}
	m.finish(&outcome{tag: "v2026.12.01", fetched: true, err: fmt.Errorf("%w: %w", mapread.ErrRelease, se)})

	if !active || !strings.Contains(text, "HTTP 404") || strings.Contains(text, "MARKER") || strings.Contains(text, "https://") {
		t.Errorf("alert %q (active %v), want one naming HTTP 404 and no URL", text, active)
	}
	if got := logs.String(); !strings.Contains(got, "status=404") || strings.Contains(got, "MARKER") || strings.Contains(got, "https://") {
		t.Errorf("logs %q, want the status and no URL", got)
	}
}
