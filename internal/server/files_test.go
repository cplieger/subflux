package server_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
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

// TestFileContent: the bytes on the disk come as they are, whatever they are, and as a
// file to save, never as a page.
func TestFileContent(t *testing.T) {
	r := newRig(t)
	plain := r.beside()
	const stem, odd = "é%20\"", "1\r\n00:00:01,000 --> 00:00:02,000\r\n<script>alert(1)</script> \xe9\r\n"
	r.report(sonarr, series("8", "Odd", 2), episode(1, r.file(stem+".mkv", "video")))
	r.file(stem+".fr.srt", odd)
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-2-s01e01"))
	r.must(err)
	at := func(inst statedb.InstanceID, name string) string {
		return "/api/instances/" + inst.String() + "/files/" + url.PathEscape(name) + "/content"
	}
	for _, c := range []struct {
		name, want string
		inst       statedb.InstanceID
	}{{"1.en.srt", line, plain}, {stem + ".fr.srt", odd, rows[0].Inst}} {
		req := func() *http.Request { return request(t, http.MethodGet, at(c.inst, c.name), "") }
		rec := httptest.NewRecorder()
		r.api.ServeHTTP(rec, req())
		httpwiretest.Contract(t, r.api, []httpwiretest.Case{{Row: "files.content", Request: req()}})
		h := rec.Header()
		if rec.Code != http.StatusOK || rec.Body.String() != c.want {
			t.Errorf("%s = %d %q, want %q", c.name, rec.Code, rec.Body, c.want)
		}
		if h.Get("Content-Type") != "application/octet-stream" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s comes as %v, want a file to save", c.name, h)
		}
		kind, saved, found := strings.Cut(h.Get("Content-Disposition"), "; filename*=UTF-8''")
		if as, err := url.PathUnescape(saved); err != nil || !found || !strings.HasPrefix(kind, "attachment; ") || as != c.name {
			t.Errorf("%s is saved as %q, %v, from %q", c.name, as, err, h.Get("Content-Disposition"))
		}
	}
	if status, e := r.call("files.content", http.MethodGet, at(plain, "1.es.srt"), "", nil); status != http.StatusNotFound || e.Code != "file_missing" {
		t.Errorf("a file that is not there = %d %s, want 404 file_missing", status, e.Code)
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

// fetched notes that 1.en.srt beside inst came from a subtitle site.
func (r *rig) fetched(inst statedb.InstanceID) {
	r.t.Helper()
	ctx, text := r.t.Context(), r.read("1.en.srt")
	info, err := os.Stat(filepath.Join(r.media, "1.en.srt"))
	r.must(err)
	cues, err := timing.ParseCues([]byte(text))
	r.must(err)
	from := statedb.Provenance{Provider: "p", Release: "Ex.S01E01-GRP", MatchedBy: 1}
	r.must(r.db.BeginDeliver(ctx, filepath.Join(r.media, "1.mkv"), statedb.PendingDeliver{
		Baseline: cues,
		Attempts: []statedb.Download{{
			At: time.Now(), Target: english(r.t), Items: []media.Key{keyOf(r.t, "tvdb-1-s01e01")}, Inst: inst, Attempt: 1, Delivered: true, Candidate: [32]byte{1}, Provenance: from,
		}},
		Record: statedb.FileRecord{
			Inst: inst, Name: "1.en.srt", Tag: english(r.t), Timing: timing.Identity{}, Provenance: &from,
			Identity: statedb.Identity{Size: info.Size(), MtimeNs: info.ModTime().UnixNano(), SHA256: sha256.Sum256([]byte(text))},
		},
	}))
	r.must(r.db.EndDeliver(ctx, inst, "1.en.srt", true))
}

// TestNeverAgain: a person throws a subtitle out for good, sees that, and takes it back.
func TestNeverAgain(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	target := "/api/instances/" + inst.String() + "/files/1.en.srt/never-again"
	throw := func(version string) (int, string) {
		status, e := r.call("files.never_again", http.MethodPost, target, "", nil, "If-Match", `"`+version+`"`)
		return status, string(e.Code)
	}
	barred := func() []wirespec.BarredDoc {
		return get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01").NeverAgain
	}
	if status, code := throw(r.version()); status != http.StatusConflict || code != "not_fetched" || r.read("1.en.srt") != line {
		t.Fatalf("a person's own file: %d %s, want 409 not_fetched and the file untouched", status, code)
	}
	r.fetched(inst)
	if status, code := throw("0000000000000000.0"); status != http.StatusPreconditionFailed || code != "stale_version" || len(barred()) != 0 {
		t.Errorf("another version: %d %s with %+v barred, want 412 stale_version and nothing", status, code, barred())
	}
	work, err := r.db.NextWork(t.Context(), 10)
	r.must(errors.Join(err, r.db.AckWork(t.Context(), work)))
	if status, code := throw(r.version()); status != http.StatusNoContent {
		t.Fatalf("a fetched file: %d %s, want 204", status, code)
	}
	if work, err = r.db.NextWork(t.Context(), 10); err != nil || len(work) != 1 || work[0].Inst != inst || work[0].Cause != statedb.Item {
		t.Errorf("to be searched are %+v, %v; want the video", work, err)
	}
	if _, err := os.Stat(filepath.Join(r.media, "1.en.srt")); !os.IsNotExist(err) {
		t.Errorf("the file afterwards: %v, want it gone", err)
	}
	got := barred()
	if len(got) != 1 || got[0].Provider != "p" || got[0].Release != "Ex.S01E01-GRP" || got[0].Target != english(t) {
		t.Fatalf("the page shows %+v barred, want the subtitle", got)
	}
	back := func(id wirespec.Count) (int, string) {
		status, e := r.call("library.take_again", http.MethodPost, fmt.Sprintf("/api/library/items/tvdb-1-s01e01/never-again/%d/take-again", id), "", nil)
		return status, string(e.Code)
	}
	if status, code := back(got[0].ID + 1); status != http.StatusNotFound || code != "not_barred" {
		t.Errorf("another number: %d %s, want 404 not_barred", status, code)
	}
	if status, code := back(got[0].ID); status != http.StatusNoContent || len(barred()) != 0 {
		t.Errorf("taking it back: %d %s with %+v barred, want 204 and nothing", status, code, barred())
	}
}

// TestChooseFile: the page of an item shows a subtitle of subflux that somebody renamed and
// copied, and a person says which file it is.
func TestChooseFile(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	r.fetched(inst)
	item := func() wirespec.ItemDoc {
		return get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01")
	}
	if got := item(); len(got.Unclear) != 0 {
		t.Fatalf("unclear before anything: %+v", got.Unclear)
	}
	r.must(os.Rename(filepath.Join(r.media, "1.en.srt"), filepath.Join(r.media, "1.en.a.srt")))
	r.file("1.en.b.srt", line)
	got := item().Unclear
	if len(got) != 1 || got[0].File.Ref.Name != "1.en.srt" || got[0].File.Provenance == nil || !slices.Equal(got[0].CouldBe, []string{"1.en.a.srt", "1.en.b.srt"}) {
		t.Fatalf("unclear = %+v, want 1.en.srt with where it came from, in either file", got)
	}
	choose := func(name, body, version string) (int, string) {
		status, e := r.call("files.choose", http.MethodPost, "/api/instances/"+inst.String()+"/files/"+name+"/choose", body, nil, "If-Match", `"`+version+`"`)
		return status, string(e.Code)
	}
	version := string(got[0].File.Version)
	for _, c := range []struct {
		name, body, version, code string
		status                    int
	}{
		{"1.en.srt", `{}`, version, "invalid_body", http.StatusBadRequest},
		{"1.en.srt", `{"file":"1.en.a.srt","none":true}`, version, "invalid_body", http.StatusBadRequest},
		{"1.en.srt", `{"file":"1.en.a.srt"}`, "0000000000000000.0", "stale_version", http.StatusPreconditionFailed},
		{"1.en.srt", `{"file":"1.en.c.srt"}`, version, "stale_version", http.StatusPreconditionFailed},
		{"1.en.a.srt", `{"none":true}`, version, "file_missing", http.StatusNotFound},
		{"1.en.srt", `{"file":"1.en.b.srt"}`, version, "", http.StatusNoContent},
		{"1.en.srt", `{"file":"1.en.b.srt"}`, version, "file_missing", http.StatusNotFound},
	} {
		if status, code := choose(c.name, c.body, c.version); status != c.status || code != c.code {
			t.Errorf("%s %s = %d %s, want %d %s", c.name, c.body, status, code, c.status, c.code)
		}
	}
	for _, f := range item().Files {
		if f.Managed != (f.Ref.Name == "1.en.b.srt") {
			t.Errorf("%s is subflux's: %v, want only 1.en.b.srt", f.Ref.Name, f.Managed)
		}
	}
}

// TestCorrectName: a name Plex reads as no language becomes one it reads, for a person's
// own file and for one subflux keeps a timing of, and never takes another file's place.
func TestCorrectName(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	files := "/api/instances/" + inst.String() + "/files/"
	r.file("1.pob.srt", line)
	of := func(name string) wirespec.FileDoc { return get[wirespec.FileDoc](r, "files.get", files+name) }
	correct := func(name string, version wirespec.Version) (doc wirespec.FileDoc, status int, code string) {
		status, e := r.call("files.correct_name", http.MethodPost, files+name+"/correct-name", "", &doc, "If-Match", `"`+string(version)+`"`)
		return doc, status, string(e.Code)
	}
	if en := of("1.en.srt"); en.BetterName != "" {
		t.Errorf("a good name gets the better name %q", en.BetterName)
	} else if _, status, code := correct("1.en.srt", en.Version); status != http.StatusConflict || code != "name_fine" {
		t.Errorf("correcting a good name = %d %s, want 409 name_fine", status, code)
	}
	bad := of("1.pob.srt")
	if bad.BetterName != "1.pt-BR.srt" {
		t.Fatalf("the better name is %q", bad.BetterName)
	}
	r.file("1.pt-BR.srt", "somebody's")
	if _, status, code := correct("1.pob.srt", bad.Version); status != http.StatusConflict || code != "name_taken" || r.read("1.pt-BR.srt") != "somebody's" || r.read("1.pob.srt") != line {
		t.Fatalf("with that name taken = %d %s, want 409 name_taken and both files as they were", status, code)
	}
	r.must(os.Remove(filepath.Join(r.media, "1.pt-BR.srt")))
	told := make(chan []string, 16)
	defer r.db.OnWritten(func(_ []media.RootKey, videos []string) { told <- videos })()
	doc, status, code := correct("1.pob.srt", bad.Version)
	if status != http.StatusOK || doc.Ref.Name != "1.pt-BR.srt" || doc.BetterName != "" || doc.Tag.String() != "pt-BR" || r.read("1.pt-BR.srt") != line {
		t.Fatalf("correcting = %d %s %+v, want the file as 1.pt-BR.srt", status, code, doc)
	}
	if _, err := os.Stat(filepath.Join(r.media, "1.pob.srt")); !os.IsNotExist(err) {
		t.Errorf("the old name: %v, want it gone", err)
	}
	if got := <-told; !slices.Equal(got, []string{filepath.Join(r.media, "1.mkv")}) {
		t.Errorf("the media servers are asked to look at %q, want the video", got)
	}

	// One subflux keeps a timing of goes along with it.
	r.file("1.cht.srt", line)
	seen := of("1.cht.srt")
	var timed wirespec.FileDoc
	if status, e := r.call("files.timing.save", http.MethodPut, files+"1.cht.srt/timing", `{"timing":{"kind":"shift","ms":1500}}`, &timed, "If-Match", `"`+string(seen.Version)+`"`); status != http.StatusOK || timed.BetterName != "1.zh-TW.srt" {
		t.Fatalf("a timing = %d %+v %+v", status, e, timed)
	}
	if doc, status, code := correct("1.cht.srt", timed.Version); status != http.StatusOK || !doc.Managed || doc.Timing == nil || *doc.Timing.Ms != 1500 {
		t.Errorf("correcting a timed file = %d %s %+v, want its timing kept", status, code, doc)
	}
}

// TestDeleteMany: each file is deleted or says why not, and none stops the others.
func TestDeleteMany(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	r.file("1.fr.srt", line)
	versions := map[string]string{}
	for _, f := range get[wirespec.ItemDoc](r, "library.item.get", "/api/library/items/tvdb-1-s01e01").Files {
		versions[string(f.Ref.Name)] = string(f.Version)
	}
	var files []string
	for _, f := range [][2]string{{"1.de.srt", versions["1.en.srt"]}, {"1.fr.srt", "0000000000000000.0"}, {"1.en.srt", versions["1.en.srt"]}} {
		files = append(files, fmt.Sprintf(`{"id":{"instance_id":%q,"name":%q},"tag":%q}`, inst, f[0], f[1]))
	}
	var got wirespec.DeletedFilesDoc
	if status, e := r.call("files.delete_many", http.MethodPost, "/api/files/delete-many", `{"items":[`+strings.Join(files, ",")+`]}`, &got); status != http.StatusOK {
		t.Fatalf("%d %s %q", status, e.Code, e.Message)
	}
	var said []string
	for _, f := range got.Items {
		text := string(f.ID.Name)
		if f.Error != nil {
			text += " " + string(f.Error.Code)
			if f.Error.Message == "" {
				t.Errorf("%s has no message", text)
			}
		}
		said = append(said, text)
	}
	if want := []string{"1.de.srt file_missing", "1.fr.srt stale_version", "1.en.srt"}; !slices.Equal(said, want) {
		t.Errorf("%q, want %q", said, want)
	}
	if _, err := os.Stat(filepath.Join(r.media, "1.en.srt")); !os.IsNotExist(err) {
		t.Errorf("the deleted file: %v, want it gone", err)
	}
	if r.read("1.fr.srt") != line {
		t.Error("the refused file changed")
	}
	if at, fields := r.refusedAt("files.delete_many", http.MethodPost, "/api/files/delete-many", `{"items":[`+files[1]+","+files[1]+`]}`); !slices.Equal(fields, []string{"items[1].id duplicate"}) {
		t.Errorf("a file named twice: %d %q, want items[1].id duplicate", at, fields)
	}
}

// TestTitleFiles: one call lists the files beside every video of a title, of one season
// when it is asked for, and a video that cannot be read says so.
func TestTitleFiles(t *testing.T) {
	r := newRig(t)
	second := episode(1, r.file("s2.mkv", "video"))
	second.Native, second.Variant, second.Numbering.Season, second.SeriesNumbering.Season = "201", "201", 2, 2
	r.report(sonarr, series("7", "Ex", 1), episode(1, r.file("1.mkv", "video")), episode(2, filepath.Join(r.media, "gone.mkv")), second)
	r.file("1.en.srt", line)
	r.file("s2.fr.srt", line)
	files := func(query string) (out []string) {
		for _, v := range get[httpwire.List[wirespec.ItemFilesDoc]](r, "library.files", "/api/library/roots/tvdb-1/files"+query).Items {
			text := v.Key.String()
			for _, f := range v.Files {
				text += fmt.Sprintf(" %s %d", f.Ref.Name, f.SizeBytes)
			}
			if v.Unread != 0 {
				b, err := v.Unread.MarshalText()
				r.must(err)
				text += " " + string(b)
			}
			out = append(out, text)
		}
		return out
	}
	size := fmt.Sprint(len(line))
	if got, want := files(""), []string{"tvdb-1-s01e01 1.en.srt " + size, "tvdb-1-s01e02 video_gone", "tvdb-1-s02e01 s2.fr.srt " + size}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if got, want := files("?season=2"), []string{"tvdb-1-s02e01 s2.fr.srt " + size}; !slices.Equal(got, want) {
		t.Errorf("the second season: %q, want %q", got, want)
	}
	lacking := func(query string) int {
		return int(get[wirespec.LackingDoc](r, "library.lacking", "/api/library/roots/tvdb-1/lacking"+query).Videos)
	}
	if got := []int{lacking(""), lacking("?season=2"), lacking("?season=9")}; !slices.Equal(got, []int{3, 1, 0}) {
		t.Errorf("%v videos lack a subtitle, want 3, 1 and 0", got)
	}
}
