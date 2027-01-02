package server_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

// start is a call that starts a job.
type start struct{ row, target, body string }

// key is an Idempotency-Key long enough to be one.
func key(n int) string { return fmt.Sprintf(`"a-key-of-the-test-%08d"`, n) }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// send sends s under k.
func (r *rig) send(s start, k string) (doc wirespec.JobDoc, code int, e httpwire.Envelope) {
	r.t.Helper()
	code, e = r.call(s.row, http.MethodPost, s.target, s.body, &doc, "Idempotency-Key", k)
	return doc, code, e
}

// startable has one episode with a video and a subtitle beside it, which every
// start can work on.
func startable(t *testing.T) (*rig, map[string]start) {
	t.Helper()
	r := newRig(t)
	video := r.file("Ex.S01E01.1080p.WEB-DL-GRP.mkv", "video")
	r.report(sonarr, series("7", "Ex", 1), episode(1, video))
	name := "Ex.S01E01.1080p.WEB-DL-GRP.en.srt"
	r.file(name, dialogue(0))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	at := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}
	r.found = []provider.Candidate{{Ref: provider.NewRef("1"), Lang: english(t), Release: "Ex.S01E01.1080p.WEB-DL-GRP", Title: "Ex", MatchedBy: rank.ID, MatchedID: media.TVDB, Covers: []media.Numbering{at}}}
	inst := "/api/instances/" + rows[0].Inst.String()
	var found wirespec.CandidateList
	if code, e := r.call("instances.candidates", http.MethodPost, inst+"/candidates", `{"target":"en"}`, &found); code != http.StatusOK {
		t.Fatalf("the search: %d %s", code, e.Code)
	}
	file := get[wirespec.FileDoc](r, "files.get", inst+"/files/"+name)
	brought := statedb.Provenance{Provider: "asite", Release: "Ex.S01E01.1080p.WEB-DL-GRP"}
	r.must(r.db.BeginDeliver(t.Context(), video, statedb.PendingDeliver{
		Baseline: must(timing.ParseCues([]byte(dialogue(0)))),
		Record:   statedb.FileRecord{Inst: rows[0].Inst, Name: "gone.en.srt", Tag: english(t), Timing: timing.Identity{}, Provenance: &brought, Identity: statedb.Identity{Size: 1}},
		Attempts: []statedb.Download{{At: time.Now(), Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, "tvdb-1-s01e01")}, Inst: rows[0].Inst, Delivered: true, Provenance: brought, Again: []byte(`{"Ref":"1","Lang":"en"}`)}},
	}))
	r.must(r.db.EndDeliver(t.Context(), rows[0].Inst, "gone.en.srt", true))
	ffmpegtest.OnPath(t, "ffmpeg", "ffprobe")
	ffmpegtest.Use(t, "hang") // a sync job that has begun does not end
	r.background(r.sync.Run)
	return r, map[string]start{
		"candidates.download": {body: `{"handle":"` + string(found.Items[0].Handle) + `","variant":"standard","keep_looking":true}`, target: "/api/candidates/download"},
		"history.fetch_again": {target: "/api/history/1/fetch-again"},
		"files.upload":        {body: `{"name":"mine.srt","target":"en","variant":"standard","item":"tvdb-1-s01e01","bytes":"` + base64.StdEncoding.EncodeToString([]byte(dialogue(0))) + `"}`, target: inst + "/files/upload"},
		"files.sync":          {body: `{"version":"` + string(file.Version) + `","method":"reference"}`, target: inst + "/files/" + name + "/sync"},
		"files.resync":        {body: `{"items":[{"tag":"` + string(file.Version) + `","id":{"instance_id":` + string(must(json.Marshal(rows[0].Inst))) + `,"name":"` + name + `"}}],"method":"audio"}`, target: "/api/files/resync"},
		"instances.search":    {target: inst + "/search"},
		"library.rescan":      {target: "/api/library/roots/tvdb-1/rescan"},
		"library.search":      {target: "/api/library/roots/tvdb-1/search?season=1"},
		"sources.scan":        {target: "/api/sources/sonarr/scan"},
	}
}

// TestStarts: a call that starts a job answers it, and the same call sent again
// gets the same answer and starts nothing, whatever has happened since.
func TestStarts(t *testing.T) {
	kinds := map[string]status.Kind{
		"candidates.download": status.Download, "history.fetch_again": status.Download, "files.upload": status.Download, "files.sync": status.Sync, "files.resync": status.Sync,
		"instances.search": status.ItemScan, "library.search": status.ItemScan, "library.rescan": status.ItemScan, "sources.scan": status.Scan,
	}
	for row, kind := range kinds {
		t.Run(row, func(t *testing.T) {
			r, starts := startable(t)
			s := starts[row]
			s.row = row
			job, code, e := r.send(s, key(1))
			if code != http.StatusAccepted {
				t.Fatalf("the start: %d %s %q", code, e.Code, e.Message)
			}
			if job.Kind != kind || job.State != status.Queued || job.OwnerID != 7 || job.Rev != 1 {
				t.Errorf("the job: %+v, want a queued %v of owner 7", job, kind)
			}
			if got := get[wirespec.JobDoc](r, "jobs.get", "/api/jobs/"+string(job.ID)); got.ID != job.ID || got.Kind != kind {
				t.Errorf("the job read back: %+v, want %+v", got, job)
			}
			r.active = nil
			if again, code, _ := r.send(s, key(1)); code != http.StatusAccepted || !reflect.DeepEqual(again, job) {
				t.Errorf("sent again once the settings are gone: %d %+v, want 202 and the first answer %+v", code, again, job)
			}
			if _, code, e := r.send(s, key(2)); code != http.StatusServiceUnavailable || e.Code != "not_configured" {
				t.Errorf("a new call without settings: %d %s, want 503 not_configured", code, e.Code)
			}
			if _, code, e := r.send(s, ""); code != http.StatusBadRequest || e.Code != httpwire.CodeIdempotencyKeyInvalid {
				t.Errorf("without a key: %d %s, want 400 %s", code, e.Code, httpwire.CodeIdempotencyKeyInvalid)
			}
			if n := r.recorded(); n != 1 {
				t.Errorf("%d jobs are recorded, want 1", n)
			}
		})
	}
}

// TestFilesOfAJob: a sync of many files says what has become of each, and no other job has
// files.
func TestFilesOfAJob(t *testing.T) {
	r, starts := startable(t)
	for row, want := range map[string]string{"files.resync": "Ex.S01E01.1080p.WEB-DL-GRP.en.srt waiting", "instances.search": ""} {
		s := starts[row]
		s.row = row
		job, code, e := r.send(s, key(len(row)))
		if code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", row, code, e.Code)
		}
		var got []string
		for _, f := range get[wirespec.JobFilesDoc](r, "jobs.files", "/api/jobs/"+string(job.ID)+"/files").Files {
			got = append(got, string(f.File.Name)+" "+f.Result)
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("the files of %s = %q, want %q", row, got, want)
		}
	}
	if code, e := r.call("jobs.files", http.MethodGet, "/api/jobs/AAAAAAAAAAAAAAAAAAAAAAAAAA/files", "", nil); code != http.StatusNotFound {
		t.Errorf("the files of a job there is not = %d %s, want 404", code, e.Code)
	}
}

// recorded counts the jobs the status holds, ended ones too.
func (r *rig) recorded() int {
	snap, _ := r.status.Snapshot()
	return len(snap.Jobs)
}

func TestStartRefusals(t *testing.T) {
	r, starts := startable(t)
	other := func(row, target, body string) start {
		s := starts[row]
		s.row = row
		if target != "" {
			s.target = target
		}
		if body != "" {
			s.body = body
		}
		return s
	}
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	r.must(r.db.PutExternal(t.Context(), rows[0].Inst, []statedb.LocalFile{{Name: "Ex.S01E01.1080p.WEB-DL-GRP.en.srt", Tag: english(t)}}))
	r.must(r.db.SetLock(t.Context(), rows[0].Inst, english(t), language.Standard, true))
	for n, c := range []struct {
		start
		want string
		code int
	}{
		{other("candidates.download", "", ""), "not_automatic", http.StatusUnprocessableEntity},
		{other("candidates.download", "", `{"handle":"AAAAAAAAAAAAAAAAAAAAAA","variant":"standard"}`), "candidate_unknown", http.StatusNotFound},
		{other("history.fetch_again", "/api/history/99/fetch-again", ""), "try_unknown", http.StatusNotFound},
		{other("files.upload", "/api/instances/99/files/upload", ""), "instance_unknown", http.StatusNotFound},
		{other("files.sync", "", `{"version":"0000000000000000.0","method":"reference"}`), "stale_version", http.StatusPreconditionFailed},
		{other("files.sync", strings.Replace(starts["files.sync"].target, ".en.srt", ".fr.srt", 1), ""), "file_missing", http.StatusNotFound},
		{other("files.sync", strings.Replace(starts["files.sync"].target, "/instances/", "/instances/9", 1), ""), "not_found", http.StatusNotFound},
		{other("files.sync", "", `{"version":"0000000000000000.0","method":"none"}`), "invalid_body", http.StatusBadRequest},
		{other("instances.search", "/api/instances/99/search", ""), "instance_unknown", http.StatusNotFound},
		{other("library.rescan", "/api/library/roots/tvdb-99/rescan", ""), "root_unknown", http.StatusNotFound},
		{other("library.rescan", "/api/library/roots/tvdb-1/rescan?source=radarr", ""), "source_unknown", http.StatusNotFound},
		{other("sources.scan", "/api/sources/other/scan", ""), "source_unknown", http.StatusNotFound},
	} {
		if _, code, e := r.send(c.start, key(n)); code != c.code || string(e.Code) != c.want {
			t.Errorf("%s %s %s = %d %s, want %d %s", c.row, c.target, c.body, code, e.Code, c.code, c.want)
		}
	}
	if n := r.recorded(); n != 0 {
		t.Errorf("%d jobs are recorded, want none", n)
	}
	stays := other("candidates.download", "", strings.Replace(starts["candidates.download"].body, `,"keep_looking":true`, "", 1))
	if _, code, e := r.send(stays, key(99)); code != http.StatusAccepted {
		t.Errorf("the same subtitle to stay = %d %s, want 202", code, e.Code)
	}
}

// TestRescanOfATitleTwoSourcesHave names both, and takes the one the call names.
func TestRescanOfATitleTwoSourcesHave(t *testing.T) {
	r, _ := startable(t)
	r.report(radarr, series("70", "Ex", 1), episode(1, r.file("Ex.S01E01.2160p.mkv", "video")))
	s := start{row: "library.rescan", target: "/api/library/roots/tvdb-1/rescan"}
	_, code, e := r.send(s, key(1))
	if code != http.StatusConflict || e.Code != "source_ambiguous" {
		t.Fatalf("with none named: %d %s, want 409 source_ambiguous", code, e.Code)
	}
	var choice struct{ Sources []string }
	r.must(json.Unmarshal(e.Detail, &choice))
	if want := []string{"radarr", "sonarr"}; !slices.Equal(choice.Sources, want) {
		t.Errorf("the choice: %q, want %q", choice.Sources, want)
	}
	s.target += "?source=sonarr"
	if job, code, e := r.send(s, key(2)); code != http.StatusAccepted || job.Source != sonarr || job.Scope != "sonarr/episode/7" {
		t.Errorf("with one named: %d %s %+v, want sonarr's title 7", code, e.Code, job)
	}
}

// TestSyncAskedTwice: a second person's click on what already runs starts
// nothing, answers that job, and keeps that answer as well.
func TestSyncAskedTwice(t *testing.T) {
	r, starts := startable(t)
	s := starts["files.sync"]
	s.row = "files.sync"
	first, code, _ := r.send(s, key(1))
	second, code2, e := r.send(s, key(2))
	if code != http.StatusAccepted || code2 != http.StatusAccepted || second.ID != first.ID {
		t.Fatalf("asked twice: %d %s, %d %s %q; want one job", code, first.ID, code2, second.ID, e.Code)
	}
	r.active = nil
	if again, code, _ := r.send(s, key(2)); code != http.StatusAccepted || again.ID != first.ID {
		t.Errorf("the second sent again: %d %s, want 202 %s", code, again.ID, first.ID)
	}
	if n := r.recorded(); n != 1 {
		t.Errorf("%d jobs are recorded, want 1", n)
	}
}
