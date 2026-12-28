package server_test

import (
	"crypto/sha256"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

// beside puts a video of one episode and the subtitle 1.en.srt into the media
// folder and answers the video's instance.
func (r *rig) beside() statedb.InstanceID {
	r.t.Helper()
	r.report(sonarr, series("7", "Ex", 1), episode(1, r.file("1.mkv", "video")))
	r.file("1.en.srt", line)
	rows, err := r.db.Copies(r.t.Context(), keyOf(r.t, "tvdb-1-s01e01"))
	r.must(err)
	return rows[0].Inst
}

// version is the subtitle's as the item's page shows it.
func (r *rig) version() string {
	r.t.Helper()
	files := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01").Files
	if len(files) != 1 {
		r.t.Fatalf("%d files, want one", len(files))
	}
	return string(files[0].Version)
}

func (r *rig) read(name string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.media, name))
	r.must(err)
	return string(b)
}

func TestGetFile(t *testing.T) {
	r := newRig(t)
	files := "/api/instances/" + r.beside().String() + "/files/"
	if got := get[wirespec.FileDoc](r, "files.get", files+"1.en.srt"); string(got.Version) != r.version() || got.Ref.Name != "1.en.srt" || got.TagName != "English" {
		t.Errorf("the file: %+v", got)
	}
	for _, name := range []string{"1.fr.srt", "1.mkv"} {
		if status, e := r.call("files.get", http.MethodGet, files+name, "", nil); status != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", name, status, e.Code)
		}
	}
}

func TestSaveTiming(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/files/1.en.srt/timing"
	seen := r.version()
	save := func(body, version string) (doc wirespec.FileDoc, status int, code string) {
		status, e := r.call("files.timing.save", http.MethodPut, target, `{"timing":`+body+`}`, &doc, "If-Match", `"`+version+`"`)
		return doc, status, string(e.Code)
	}
	doc, status, code := save(`{"kind":"shift","ms":1500}`, seen)
	if status != http.StatusOK || !doc.Managed || doc.Timing == nil || *doc.Timing.Ms != 1500 || !strings.Contains(r.read("1.en.srt"), "00:00:02,500 --> 00:00:03,500") {
		t.Fatalf("a shift: %d %s %+v, and on disk %q", status, code, doc, r.read("1.en.srt"))
	}
	if now := r.version(); now != string(doc.Version) || now == seen {
		t.Errorf("the page shows version %s, the answer said %s", now, doc.Version)
	}
	if _, status, code := save(`{"kind":"shift","ms":9000}`, seen); status != http.StatusPreconditionFailed || code != "stale_version" {
		t.Errorf("with the version from before: %d %s, want 412 stale_version", status, code)
	}
	if _, status, code := save(`{"kind":"piecewise","scale":1,"segments":[{"from_ms":0,"to_ms":500,"offset_ms":1},{"from_ms":700,"to_ms":0,"offset_ms":2}]}`, string(doc.Version)); status != http.StatusBadRequest || code != "timing_invalid" {
		t.Errorf("segments with a hole: %d %s, want 400 timing_invalid", status, code)
	}
	if _, status, code := save(`{"kind":"identity"}`, string(doc.Version)); status != http.StatusOK || !strings.Contains(r.read("1.en.srt"), "00:00:01,000 --> 00:00:02,000") {
		t.Errorf("back to the original: %d %s, and on disk %q", status, code, r.read("1.en.srt"))
	}
}

func TestFileCallsSayThatTheVideoHasGone(t *testing.T) {
	r := newRig(t)
	files := "/api/instances/" + r.beside().String() + "/files/1.en.srt"
	seen := r.version()
	r.must(os.Remove(filepath.Join(r.media, "1.mkv")))
	r.refuses(files, seen, http.StatusConflict, "video_gone")
}

// refuses holds each call on one file, which its caller saw as seen, to one
// refusal.
func (r *rig) refuses(file, seen string, status int, code string) {
	r.t.Helper()
	tag := `"` + seen + `"`
	for row, call := range map[string]func() (int, httpwire.Envelope){
		"files.timing.save": func() (int, httpwire.Envelope) {
			return r.call("files.timing.save", http.MethodPut, file+"/timing", `{"timing":{"kind":"identity"}}`, nil, "If-Match", tag)
		},
		"files.render": func() (int, httpwire.Envelope) {
			return r.call("files.render", http.MethodPost, file+"/render", `{"version":`+tag+`,"timing":{"kind":"identity"}}`, nil)
		},
		"files.delete": func() (int, httpwire.Envelope) {
			return r.call("files.delete", http.MethodDelete, file, "", nil, "If-Match", tag)
		},
	} {
		if got, e := call(); got != status || string(e.Code) != code {
			r.t.Errorf("%s = %d %s, want %d %s", row, got, e.Code, status, code)
		}
	}
}

func TestFileThatCannotBeRead(t *testing.T) {
	r := newRig(t)
	files := "/api/instances/" + r.beside().String() + "/files/1.en.srt"
	r.file("1.en.srt", strings.Repeat("x", 16<<20+1))
	if got := get[wirespec.FileDoc](r, "files.get", files); !got.Unreadable || got.Version != "" {
		t.Errorf("a file over 16 MiB: %+v, want it unreadable and with no version", got)
	}
	r.refuses(files, "0000000000000000.0", http.StatusUnprocessableEntity, "file_unreadable")
}

// TestFileWithAnUnfinishedWrite: a write that waits to be taken up again does not
// make the file vanish.
func TestFileWithAnUnfinishedWrite(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	seen := r.version()
	r.must(r.db.BeginDelete(t.Context(), filepath.Join(r.media, "1.mkv"), inst, "1.en.srt", sha256.Sum256([]byte(line))))
	if got := get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01"); len(got.Files) != 0 || !slices.Equal(got.Writing, []string{"1.en.srt"}) {
		t.Errorf("the item lists %+v and is writing %q, want the file there", got.Files, got.Writing)
	}
	r.refuses("/api/instances/"+inst.String()+"/files/1.en.srt", seen, http.StatusServiceUnavailable, "write_pending")
}

func TestRenderWritesNothing(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/files/1.en.srt/render"
	var doc wirespec.RenderDoc
	status, e := r.call("files.render", http.MethodPost, target, `{"version":"`+r.version()+`","timing":{"kind":"shift","ms":5000},"from_ms":4000}`, &doc)
	if status != http.StatusOK || !strings.HasPrefix(doc.VTT, "WEBVTT") || !strings.Contains(doc.VTT, "00:00:02.000 --> 00:00:03.000") {
		t.Errorf("the preview: %d %s %q, want the cue two seconds in", status, e.Code, doc.VTT)
	}
	if got := r.read("1.en.srt"); got != line {
		t.Errorf("the file reads %q after a preview", got)
	}
	if status, e := r.call("files.render", http.MethodPost, target, `{"version":"0000000000000000.0","timing":{"kind":"identity"}}`, nil); status != http.StatusPreconditionFailed || e.Code != "stale_version" {
		t.Errorf("another version: %d %s, want 412 stale_version", status, e.Code)
	}
}

func TestDeleteFile(t *testing.T) {
	r := newRig(t)
	files := "/api/instances/" + r.beside().String() + "/files/"
	del := func(name, version string) (int, string) {
		status, e := r.call("files.delete", http.MethodDelete, files+name, "", nil, "If-Match", `"`+version+`"`)
		return status, string(e.Code)
	}
	seen := r.version()
	if status, code := del("1.en.srt", "0000000000000000.0"); status != http.StatusPreconditionFailed || code != "stale_version" {
		t.Errorf("another version: %d %s, want 412 stale_version", status, code)
	}
	if status, code := del("1.fr.srt", seen); status != http.StatusNotFound || code != "file_missing" {
		t.Errorf("a file that is not there: %d %s, want 404 file_missing", status, code)
	}
	if got := r.read("1.en.srt"); got != line {
		t.Fatalf("the refused calls left %q", got)
	}
	if status, code := del("1.en.srt", seen); status != http.StatusNoContent {
		t.Errorf("the file: %d %s, want 204", status, code)
	}
	if _, err := os.Stat(filepath.Join(r.media, "1.en.srt")); !os.IsNotExist(err) {
		t.Errorf("after its deletion: %v, want it gone", err)
	}
	if _, err := os.Stat(filepath.Join(r.media, "1.mkv")); err != nil {
		t.Errorf("the video: %v, want it untouched", err)
	}
}
