package mediawrite_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/slogx/capture"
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
// alert names the root by its id in its source (a /metrics label) and by
// its id and origins in its text, never by its path.
func TestUnavailableRootNamesNoPath(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "MARKER"), filepath.Join(dir, "b")
	writeFile(t, filepath.Join(b, "Show", "S01E01.mkv"), "video")
	alerts := &fakeAlerts{}
	roots := rootsOf(a, b)
	roots.setOrigins(a, "sonarr path mapping 2")
	w := newWriter(t, mediawrite.Deps{Store: openStore(t), Roots: roots, Alerts: alerts}, nil)
	run(t, w)
	want := "Media root " + mediawrite.RootID(a) + " (sonarr path mapping 2) is unavailable"
	alerts.mu.Lock()
	defer alerts.mu.Unlock()
	n := 0
	for src, text := range alerts.active {
		if ofKind(src, status.MediaRootAlerts) {
			n++
			if !strings.HasPrefix(text, want) {
				t.Errorf("alert %s: %q; want it to start %q", src, text, want)
			}
		}
		if strings.Contains(string(src), "MARKER") || strings.Contains(text, "MARKER") {
			t.Errorf("alert %s: %q; want no root path", src, text)
		}
	}
	if n != 1 {
		t.Errorf("%d media root alerts, want the missing root's", n)
	}
}
