package align

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/timing"
)

// speech is a film's worth of lines, at times that repeat nowhere, moved by d.
func speech(word string, d time.Duration) string {
	var b strings.Builder
	at := 20 * time.Second
	for i := range 400 {
		at += time.Duration(2500+(i*i*37)%6100) * time.Millisecond
		end := at + time.Duration(900+(i*53)%1900)*time.Millisecond
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s number %d\n\n", i+1, stamp(at+d), stamp(end+d), word, i)
	}
	return b.String()
}

func stamp(d time.Duration) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, d.Milliseconds()%1000)
}

type bench struct {
	*testing.T
	a     *Aligner
	video string
	fr    language.Tag
}

// newBench has one video with an English text track, made by ffmpeg.
func newBench(t *testing.T) *bench {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	media := t.TempDir()
	b := &bench{T: t, video: filepath.Join(media, "a.mkv")}
	sub := filepath.Join(t.TempDir(), "en.srt")
	b.must(os.WriteFile(sub, []byte(speech("line", 0)), 0o644))
	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-i", sub, "-c:s", "srt", "-metadata:s:s:0", "language=eng", b.video).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "subflux.db"), bolttable.Options{})
	b.must(err)
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	quiet := slog.New(slog.DiscardHandler)
	d := disk.New(st, func() []string { return []string{media} }, quiet)
	v, err := d.VersionOf(b.video)
	b.must(err)
	b.must(st.SetTracks(t.Context(), b.video, &store.Tracks{Version: v, List: []store.Track{{Lang: "en", Codec: "srt"}}}))
	b.a = New(st, d, quiet)
	b.fr, _ = language.Parse("fr")
	return b
}

func (b *bench) must(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func TestASubtitleIsMovedToTheVideo(t *testing.T) {
	b := newBench(t)
	how := timing.Decision{Action: timing.ActionReference}
	for _, off := range []time.Duration{0, 1700 * time.Millisecond, -2300 * time.Millisecond} {
		got, err := b.a.Align(t.Context(), b.video, []byte(speech("ligne", off)), b.fr, how)
		b.must(err)
		if d := time.Duration(got.OffsetMs)*time.Millisecond + off; got.Verdict != timing.Verified || d.Abs() > 60*time.Millisecond {
			t.Errorf("moved by %v: %+v", off, got.Outcome)
		}
	}
	if len(b.a.kept) != 1 {
		t.Errorf("the track was read %d times", len(b.a.kept))
	}
}

func TestTheSecondTrackHelpsWhenTheFirstIsBroken(t *testing.T) {
	b := newBench(t)
	v, err := b.a.disk.VersionOf(b.video)
	b.must(err)
	b.must(b.a.store.SetTracks(t.Context(), b.video, &store.Tracks{Version: v, List: []store.Track{{Lang: "de", Codec: "srt", Index: 7}, {Lang: "en", Codec: "srt", Kind: "sdh"}}}))
	got, err := b.a.Align(t.Context(), b.video, []byte(speech("ligne", time.Second)), b.fr, timing.Decision{Action: timing.ActionReference})
	if err != nil || got.Verdict != timing.Verified {
		t.Errorf("%+v, %v", got.Outcome, err)
	}
}

func TestWhatCannotBeChecked(t *testing.T) {
	b := newBench(t)
	how := timing.Decision{Action: timing.ActionReference}
	en, _ := language.Parse("en")
	text := []byte(speech("line", time.Second))
	got, err := b.a.Align(t.Context(), b.video, text, en, how)
	if err != nil || got.Verdict != timing.Unverified || got.Timing != (timing.Identity{}) {
		t.Errorf("a track in its own language: %+v, %v", got.Outcome, err)
	}
	b.a.run.FFmpeg = "no-such-program"
	got, err = b.a.Align(t.Context(), b.video, text, b.fr, how)
	if err != nil || got.Verdict != timing.Unverified {
		t.Errorf("without ffmpeg: %+v, %v", got.Outcome, err)
	}
	if got, err = b.a.Align(t.Context(), b.video, text, b.fr, timing.Decision{Action: timing.Skip}); err != nil || got.Verdict != timing.Trusted {
		t.Errorf("not to be timed: %+v, %v", got.Outcome, err)
	}
	if _, err := b.a.Align(t.Context(), b.video, []byte("no subtitle"), b.fr, how); !errors.Is(err, timing.ErrFormatUnsupported) {
		t.Errorf("%v, want ErrFormatUnsupported", err)
	}
}

func TestAnotherCutIsRefused(t *testing.T) {
	b := newBench(t)
	whole := strings.SplitAfter(speech("ligne", 0), "\n\n")
	// 200 lines later the video goes on 60 seconds earlier than the subtitle.
	cut := strings.Join(whole[:200], "") + strings.Join(strings.SplitAfter(speech("ligne", time.Minute), "\n\n")[200:], "")
	if got, err := b.a.Align(t.Context(), b.video, []byte(cut), b.fr, timing.Decision{Action: timing.ActionReference}); !errors.Is(err, subsync.ErrDifferentCut) {
		t.Errorf("%+v, %v; want ErrDifferentCut", got.Outcome, err)
	}
}

func TestTheShiftGivesTheOriginalBack(t *testing.T) {
	cues, err := timing.ParseCues([]byte("1\n00:00:01,000 --> 00:00:04,000\na\n\n2\n00:00:09,000 --> 00:00:10,000\nb\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := ShiftOf(cues, timing.Shift{Ms: -2000})
	if s.Offset != -2*time.Second || s.Rate != 0 || len(s.Early) != 1 || s.Early[0] != time.Second {
		t.Errorf("%+v", s)
	}
	if s = ShiftOf(cues, timing.Linear{Scale: 1.001, OffsetMs: 40}); s.Rate != 1.001 || s.Offset != 40*time.Millisecond || s.Early != nil {
		t.Errorf("%+v", s)
	}
}
