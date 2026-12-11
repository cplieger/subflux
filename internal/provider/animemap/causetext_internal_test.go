package animemap

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/animap/mapread"
)

// TestFailureNamesNoURL: a refused release whose answer URL carries a
// signed asset query fails the refresh, and the refresh's log names the
// status and not the URL.
func TestFailureNamesNoURL(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	m := New()
	var failing bool
	m.Report("animetosho", func(f bool, _ time.Time) { failing = f })
	m.flight, m.cancel = make(chan struct{}), func() {}
	se := &mapread.StatusError{URL: "https://release-assets.githubusercontent.com/x?sig=MARKER", Code: 404}
	m.finish(&outcome{tag: "v2026.12.01", fetched: true, err: fmt.Errorf("%w: %w", mapread.ErrRelease, se)})

	if !failing {
		t.Error("the refused release reported no failure")
	}
	if got := logs.String(); !strings.Contains(got, "status=404") || strings.Contains(got, "MARKER") || strings.Contains(got, "https://") {
		t.Errorf("logs %q, want the status and no URL", got)
	}
}
