package mediawrite_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/status"
)

// TestRefusalNamesNoSubtitle pins that a write refused because its
// subtitle changed outside subflux names the instance, never the
// subtitle's file name, in its error and its logs.
func TestRefusalNamesNoSubtitle(t *testing.T) {
	root := filepath.Join(t.TempDir(), "b")
	video := filepath.Join(root, "Show", "MARKER.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	ids, keys := seedKeys(t, store, video)
	log, rec := capture.New()
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root), Logger: log}, nil)
	run(t, w)
	sub := filepath.Join(filepath.Dir(video), "MARKER.en.srt")
	landed := landRecord(t, store, ids[0], keys[0], sub, srtOf("subflux's"))
	if err := os.WriteFile(sub, []byte(srtOf("the user's edit")), 0o600); err != nil {
		t.Fatal(err)
	}
	err := w.Delete(t.Context(), mediawrite.RefOf(landed), expectOf(landed))
	if err == nil {
		t.Fatal("Delete of a subtitle changed outside subflux succeeded")
	}
	if text := logText(rec); strings.Contains(err.Error(), "MARKER") || strings.Contains(text, "MARKER") {
		t.Errorf("error %q, logs %q; want no subtitle name", err, text)
	}
}

// TestUnavailableRootNamesNoPath pins that an unavailable media root's
// condition names the root by its id (a /metrics label), never by its path.
func TestUnavailableRootNamesNoPath(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "MARKER"), filepath.Join(dir, "b")
	writeFile(t, filepath.Join(b, "Show", "S01E01.mkv"), "video")
	alerts := &fakeAlerts{}
	roots := rootsOf(a, b)
	roots.setOrigins(a, "sonarr path mapping 2")
	store := openStore(t)
	seed(t, store, filepath.Join(a, "Show", "S01E01.mkv"))
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: roots, Alerts: alerts}, nil)
	run(t, w)
	alerts.mu.Lock()
	defer alerts.mu.Unlock()
	for k := range alerts.active {
		if k.code != status.CodeMediaRoot || k.id != mediawrite.RootID(a) {
			t.Errorf("condition %+v; want only the missing root's, by its id", k)
		}
	}
	if len(alerts.active) != 1 {
		t.Errorf("%d conditions, want the missing root's", len(alerts.active))
	}
}

// TestUnavailableRootLogsItsCause pins that an unavailable media root's
// cause reaches the log once per outage, naming the root by its id.
func TestUnavailableRootLogsItsCause(t *testing.T) {
	a := filepath.Join(t.TempDir(), "missing")
	logs, store := &logRecords{}, openStore(t)
	seed(t, store, filepath.Join(a, "S01E01.mkv"))
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a), Alerts: &fakeAlerts{}, Logger: slog.New(logs)}, nil)
	run(t, w)
	if mediawrite.ProbeNow(t.Context(), w, a) {
		t.Fatal("a probe of the missing root found it available")
	}
	logs.mu.Lock()
	defer logs.mu.Unlock()
	var lines []slog.Record
	for _, r := range logs.recs {
		if r.Level == slog.LevelWarn && r.Message == "media_root.folder.unavailable" {
			lines = append(lines, r)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("%d WARN lines for one outage, want 1", len(lines))
	}
	var cause, root string
	lines[0].Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "error":
			cause = a.Value.String()
		case "root_id":
			root = a.Value.String()
		}
		return true
	})
	if cause == "" || root != mediawrite.RootID(a) {
		t.Errorf("the WARN line has error %q, root %q; want a cause and the root's id %q", cause, root, mediawrite.RootID(a))
	}
}
