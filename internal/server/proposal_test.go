package server_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

// dialogue is 150 lines at uneven times, all later by shift.
func dialogue(shift time.Duration) string {
	stamp := func(d time.Duration) string {
		d += shift
		return fmt.Sprintf("%02d:%02d:%02d,%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, d.Milliseconds()%1000)
	}
	var b strings.Builder
	at, x := 5*time.Second, uint32(12345)
	some := func(below uint32) time.Duration {
		x = x*1664525 + 1013904223
		return time.Duration(x>>8%below) * time.Millisecond
	}
	for i := range 150 {
		length := 800*time.Millisecond + some(3200)
		fmt.Fprintf(&b, "%d\n%s --> %s\nLine %d of the dialogue.\n\n", i+1, stamp(at), stamp(at+length), i+1)
		at += length + 300*time.Millisecond + some(5700)
	}
	return b.String()
}

// TestProposalForAFileOfTheUser: subflux decided nothing about a subtitle it did
// not download, and can still show and write what a sync of it found.
func TestProposalForAFileOfTheUser(t *testing.T) {
	r := newRig(t)
	inst := r.beside()
	r.file("1.en.srt", dialogue(-1500*time.Millisecond))
	ffmpegtest.OnPath(t, "ffmpeg", "ffprobe")
	inside := t.TempDir()
	r.must(os.WriteFile(filepath.Join(inside, "2"), []byte(dialogue(0)), 0o600))
	ffmpegtest.UseFor(t, ffmpegtest.Probe, `probe:{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","r_frame_rate":"25/1"},{"index":2,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"jpn"}}]}`)
	ffmpegtest.UseFor(t, ffmpegtest.Extract, "stream-file:"+inside)
	r.background(r.sync.Run)
	inv, err := r.writer.List(t.Context(), inst, mediawrite.ListOptions{UnmanagedExpect: true})
	r.must(err)
	job, err := r.sync.Propose(t.Context(), syncsched.ProposeRequest{Owner: 7, File: inv.Files[0].File, Expect: inv.Files[0].Expect, Method: timing.MethodReference})
	r.must(err)
	for began := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		if j, _, err := r.status.Get(t.Context(), job.ID); err != nil || time.Since(began) > 20*time.Second {
			t.Fatalf("the job does not end: %+v, %v", j, err)
		} else if j.State == status.Done {
			break
		}
	}
	base := "/api/jobs/" + string(job.ID)
	got := get[wirespec.ProposalDoc](r, "jobs.proposal", base+"/proposal")
	if got.Timing.Kind != wirespec.TimingShift || *got.Timing.Ms != 1500 || got.File.Name != "1.en.srt" || got.Outcome.Decision != nil {
		t.Errorf("the proposal: %+v, want a shift of 1500 ms with no decision", got)
	}
	version := string(got.Version)
	apply := func() (doc wirespec.FileDoc, status int, code string) {
		status, e := r.call("jobs.apply_proposal", http.MethodPost, base+"/apply-proposal", "", &doc, "If-Match", `"`+version+`"`)
		return doc, status, string(e.Code)
	}
	r.caller = status.Caller{Owner: 8, Admin: true}
	if _, status, code := apply(); status != http.StatusNotFound || code != "proposal_unknown" {
		t.Errorf("somebody else takes it: %d %s, want 404 proposal_unknown", status, code)
	}
	r.caller = status.Caller{Owner: 7}
	version = "0000000000000000.1"
	if _, status, code := apply(); status != http.StatusPreconditionFailed || code != "stale_version" {
		t.Errorf("with a version the proposal does not show: %d %s, want 412 stale_version", status, code)
	}
	version = string(got.Version)
	now, err := os.Stat(filepath.Join(r.media, "1.mkv"))
	r.must(err)
	r.file("1.mkv", "another cut")
	if _, status, code := apply(); status != http.StatusPreconditionFailed || code != "stale_version" || r.read("1.en.srt") != dialogue(-1500*time.Millisecond) {
		t.Errorf("with another video in its place: %d %s, want 412 stale_version and the lines as they were", status, code)
	}
	r.file("1.mkv", "video")
	r.must(os.Chtimes(filepath.Join(r.media, "1.mkv"), now.ModTime(), now.ModTime()))
	if doc, status, code := apply(); status != http.StatusOK || !doc.Managed || r.read("1.en.srt") != dialogue(0) {
		t.Errorf("its starter takes it: %d %s %+v, want the lines where the video has them", status, code, doc)
	}
	if _, status, code := apply(); status != http.StatusPreconditionFailed || code != "stale_version" {
		t.Errorf("taken twice: %d %s, want 412 stale_version", status, code)
	}
}
