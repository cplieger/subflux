package search_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

const (
	heldText  = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	movedText = "1\n00:00:03,000 --> 00:00:04,000\nHello\n"
)

// fitter answers each Align as told and keeps what it was asked.
type fitter struct {
	err      error
	timing   timing.Timing
	verdict  timing.Verdict
	method   timing.Method
	texts    []string
	decision timing.Decision
}

func (f *fitter) Align(_ context.Context, _ statedb.InstanceID, payload []byte, _ language.Tag, d timing.Decision) (syncsched.Aligned, error) {
	f.texts, f.decision = append(f.texts, string(payload)), d
	cues, err := timing.ParseCues(payload)
	if err != nil || f.err != nil && f.verdict == 0 {
		return syncsched.Aligned{}, f.err
	}
	return syncsched.Aligned{Cues: cues, Timing: f.timing, Outcome: timing.Outcome{Decision: d, Method: f.method, Verdict: f.verdict, OffsetMs: timing.OffsetMs(f.timing)}}, f.err
}

// replaceVideo puts another video in the place of inst's, of size bytes.
func (r *rig) replaceVideo(inst statedb.InstanceID, size int, tracks []statedb.EmbeddedTrack) {
	r.t.Helper()
	path := videoOf(r.t, r.db, inst)
	b := make([]byte, size)
	b[0] = 2
	if err := os.WriteFile(path, b, 0o644); err != nil {
		r.t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		r.t.Fatal(err)
	}
	r.storeProbe(inst, path, tracks)
}

const (
	sameSize = 256 << 10
	newSize  = 300 << 10
)

// held is inst's one record and the text of its file.
func (r *rig) held(inst statedb.InstanceID) (statedb.FileRecord, string) {
	r.t.Helper()
	recs, err := r.db.Files(r.t.Context(), inst)
	if err != nil || len(recs) != 1 {
		r.t.Fatalf("Files = %d records, %v, want one", len(recs), err)
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(videoOf(r.t, r.db, inst)), recs[0].Name))
	if err != nil {
		r.t.Fatal(err)
	}
	return recs[0], string(b)
}

func TestReplacedVideo(t *testing.T) {
	t.Parallel()
	other := verified(rank.Exact)
	other.Release = "Show.S01E01.720p.HDTV.x264-OTHER"
	for name, c := range map[string]struct {
		fitter   fitter
		held     statedb.Provenance
		text     string
		verdict  timing.Verdict
		action   timing.Action
		fit      rank.Fit
		searches bool // with a result that fits no better
	}{
		"the text fits it": {
			fitter: fitter{timing: timing.Shift{Ms: 2000}, verdict: timing.Verified, method: timing.MethodReference},
			held:   other, text: movedText, verdict: timing.Verified, action: timing.ActionReference, fit: rank.Other,
		},
		"the text is of its release, and nothing measures it": {
			fitter: fitter{timing: timing.Identity{}, verdict: timing.Unverified},
			held:   verified(rank.Other), text: heldText, verdict: timing.Trusted, action: timing.Skip, fit: rank.SameRelease,
		},
		"the text is of its release and fits": {
			fitter: fitter{timing: timing.Shift{Ms: 2000}, verdict: timing.Verified, method: timing.MethodReference},
			held:   verified(rank.Other), text: movedText, verdict: timing.Verified, action: timing.ActionReference, fit: rank.SameRelease,
		},
		"the name of its release is an older video's": {
			fitter: fitter{err: syncsched.ErrDifferentCut},
			held:   verified(rank.Other), text: heldText, verdict: timing.Unverified, action: timing.ActionReference, fit: rank.SameRelease, searches: true,
		},
		"another cut": {
			fitter: fitter{err: syncsched.ErrDifferentCut},
			held:   other, text: heldText, verdict: timing.Unverified, action: timing.ActionReference, fit: rank.Other, searches: true,
		},
		"nothing says how it fits": {
			fitter: fitter{timing: timing.Identity{}, verdict: timing.Unverified},
			held:   other, text: heldText, verdict: timing.Unverified, action: timing.ActionReference, fit: rank.Other, searches: true,
		},
		"the timing failed": {
			fitter: fitter{err: syncsched.ErrSyncFailed, timing: timing.Identity{}, verdict: timing.Unverified},
			held:   other, text: heldText, verdict: timing.Unverified, action: timing.ActionReference, fit: rank.Other, searches: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.cfg.Upgrades = false // what the other video needs is no upgrade
				r.timing = timing.Config{Sync: true}
				r.provider("p", "en").answer(nil, cand(1, "en", otherFit, withRef("no better")))
				inst := r.seedHeld(textTrack, c.held, time.Now().Add(-30*day))
				r.aligner = &c.fitter
				r.replaceVideo(inst, newSize, textTrack)
				got := r.pick(inst, statedb.Scan)
				rec, text := r.held(inst)
				if text != c.text {
					t.Errorf("the file is %q, want %q", text, c.text)
				}
				if p := rec.Provenance; p.Timing.Verdict != c.verdict || p.Timing.Decision.Action != c.action || p.Fit != c.fit {
					t.Errorf("verdict %v by action %v at fit %v, want %v, %v, %v", p.Timing.Verdict, p.Timing.Decision.Action, p.Fit, c.verdict, c.action, c.fit)
				}
				if rec.VideoSize != newSize || !rec.Rejudged.Equal(time.Now()) {
					t.Errorf("made for a video of %d bytes, judged anew at %v, want %d and now", rec.VideoSize, rec.Rejudged, newSize)
				}
				if picked := len(got) > 0 && len(pickOf(t, got, "en", language.Standard).Ranked) > 0; picked != c.searches {
					t.Errorf("a result that fits no better takes its place: %v, want %v", picked, c.searches)
				}
				r.pick(inst, statedb.Scan)
				if want := []string{heldText}; len(c.fitter.texts) != 1 || c.fitter.texts[0] != want[0] {
					t.Errorf("aligned %q in two runs, want the text as the site had it, once", c.fitter.texts)
				}
			})
		})
	}
}

// TestReplacedVideo_nothingToMeasure: without a track to time against, only a
// release that fits the new video better takes the place of the old one's
// subtitle, and only while the upgrade window lasts.
func TestReplacedVideo_nothingToMeasure(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", otherFit, withRef("equal")), cand(1, "en", sameRelease, withRef("closer")))
		held := verified(rank.Exact)
		held.Release = "Show.S01E01.720p.HDTV.x264-OTHER"
		inst := r.seedHeld(nil, held, time.Now().Add(-30*day))
		r.aligner = &fitter{timing: timing.Identity{}, verdict: timing.Unverified}
		r.replaceVideo(inst, newSize, nil)
		for _, when := range []string{"at once", "days later"} {
			if got := releases(pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)); len(got) != 1 || got[0] != stem(1) {
				t.Errorf("%s: ranked %v, want only the release of the new video", when, got)
			}
			time.Sleep(3 * day)
		}
		time.Sleep(4 * day)
		asked := p.calls()
		if got := r.pick(inst, statedb.Scan); len(got) != 0 || p.calls() != asked {
			t.Errorf("after the upgrade window the scan wants %+v and asked %d times, want nothing", got, p.calls()-asked)
		}
	})
}

// TestReplacedVideo_noTiming: with timing switched off nothing is measured, and the
// timing there is stays.
func TestReplacedVideo_noTiming(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en")
		held := verified(rank.Other)
		held.Release = "Show.S01E01.720p.HDTV.x264-OTHER"
		inst := r.seedHeld(textTrack, held, time.Now().Add(-30*day))
		rec, _ := r.held(inst)
		moved := timing.Outcome{Verdict: timing.Verified, Method: timing.MethodReference, OffsetMs: 2000}
		if _, err := r.writer.Retime(t.Context(), mediawrite.RefOf(rec), mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256}, timing.Shift{Ms: 2000}, &moved, statedb.VideoStamp{}, 0); err != nil {
			t.Fatal(err)
		}
		r.aligner = &fitter{timing: timing.Identity{}, verdict: timing.Trusted}
		r.replaceVideo(inst, newSize, textTrack)
		r.pick(inst, statedb.Scan)
		if rec, text := r.held(inst); text != movedText || rec.VideoSize != newSize || rec.Provenance.Timing.OffsetMs != 2000 || rec.Provenance.Timing.Verdict != timing.Unverified {
			t.Errorf("the file is %q for %d bytes at offset %d, verdict %v; want its earlier timing, unverified", text, rec.VideoSize, rec.Provenance.Timing.OffsetMs, rec.Provenance.Timing.Verdict)
		}
	})
}

func TestReplacedVideo_leavesAlone(t *testing.T) {
	t.Parallel()
	picked, timed := verified(rank.Other), verified(rank.Other)
	picked.Manual = true
	timed.Timing = timing.Outcome{Verdict: timing.Verified, Method: timing.MethodNone}
	for name, c := range map[string]struct {
		held   statedb.Provenance
		size   int
		locked bool
	}{
		"the same video with another time": {held: verified(rank.Other), size: sameSize},
		"one a person picked":              {held: picked, size: newSize},
		"one a person timed":               {held: timed, size: newSize},
		"one of a locked language":         {held: verified(rank.Other), size: newSize, locked: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.provider("p", "en").answer(nil, cand(1, "en", sameRelease)).serve("ref-en-01", nil, srtBytes)
				inst := r.seedHeld(textTrack, c.held, time.Now())
				if c.locked {
					if err := r.db.SetLock(t.Context(), inst, mustTag("en"), language.Standard, true); err != nil {
						t.Fatal(err)
					}
				}
				before, _ := r.held(inst)
				f := &fitter{timing: timing.Shift{Ms: 2000}, verdict: timing.Verified, method: timing.MethodReference}
				r.aligner = f
				r.replaceVideo(inst, c.size, textTrack)
				if c.size == newSize {
					r.mustRun(inst, statedb.Scan)
				} else {
					r.pick(inst, statedb.Scan)
				}
				if rec, text := r.held(inst); text != heldText || rec.Generation != before.Generation || len(f.texts) != 0 {
					t.Errorf("the file is %q at generation %d after %d alignments, want it as it was", text, rec.Generation, len(f.texts))
				}
			})
		})
	}
}

// TestReplacedVideo_triesAgain: what a site offered and the old video refused is
// tried on the new one.
func TestReplacedVideo_triesAgain(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", otherFit)).serve("ref-en-01", nil, srtBytes)
		item := episode(1)
		item.AirDate = "1999-06-01" // so nobody asks for it often
		inst := r.seed(show, textTrack, item)[0]
		r.aligner = &fitter{err: syncsched.ErrDifferentCut}
		r.mustRun(inst, statedb.Scan)
		r.mustRun(inst, statedb.Scan)
		asked := p.calls()
		r.mustRun(inst, statedb.Scan)
		if n := len(p.fetches()); n != 1 || p.calls() != asked {
			t.Fatalf("fetched %d times for the first video and asked while the site waits: %v; want once and no", n, p.calls() != asked)
		}
		if row := r.history(keyOf(t, show, episode(1)))[0]; row.VideoSize != sameSize || row.Refusal != search.RefusalDifferentCut {
			t.Errorf("the try is for a video of %d bytes with refusal %q", row.VideoSize, row.Refusal)
		}
		r.replaceVideo(inst, newSize, textTrack)
		r.aligner = &fitter{timing: timing.Identity{}, verdict: timing.Verified, method: timing.MethodReference}
		r.mustRun(inst, statedb.Scan)
		if rec, _ := r.held(inst); len(p.fetches()) != 2 || rec.VideoSize != newSize || rec.Provenance.Provider != "p" {
			t.Errorf("fetched %d times, holding %+v, want it tried on the new video and saved", len(p.fetches()), rec)
		}
		if row := r.history(keyOf(t, show, episode(1)))[0]; !row.Delivered || row.VideoSize != newSize {
			t.Errorf("the newest try is %+v, want the one saved for the new video", row)
		}
	})
}

// TestReplacedVideo_oneFile: what the same search finds takes the place of the
// subtitle that fits the new video no more.
func TestReplacedVideo_oneFile(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.timing = timing.Config{Sync: true}
		r.provider("p", "en").answer(nil, cand(1, "en", sameRelease)).serve("ref-en-01", nil, srtBytes)
		held := verified(rank.Exact)
		held.Release = "Show.S01E01.720p.HDTV.x264-OTHER"
		item := episode(1)
		inst := r.seed(show, textTrack, item)[0]
		r.deliver(inst, keyOf(t, show, item), stem(1)+".en.1.srt", mustTag("en"), language.Flags{}, held, language.Standard, time.Now().Add(-30*day))
		r.aligner = fits(func(d timing.Decision) error {
			if d.Action == timing.Skip {
				return nil
			}
			return syncsched.ErrDifferentCut
		})
		dir := filepath.Dir(videoOf(t, r.db, inst))
		r.replaceVideo(inst, newSize, textTrack)
		r.mustRun(inst, statedb.Scan)
		if rec, _ := r.held(inst); rec.Name != stem(1)+".en.srt" || rec.Provenance.Release != stem(1) || rec.VideoSize != newSize {
			t.Errorf("beside the new video lies %s of %s for %d bytes, want the new release's alone", rec.Name, rec.Provenance.Release, rec.VideoSize)
		}
		if files, err := filepath.Glob(filepath.Join(dir, "*.srt")); err != nil || len(files) != 1 {
			t.Errorf("the folder has %q, %v; want one subtitle", files, err)
		}
	})
}

// fits answers each Align by its decision alone, with the timing as it is.
type fits func(timing.Decision) error

func (f fits) Align(ctx context.Context, inst statedb.InstanceID, payload []byte, tag language.Tag, d timing.Decision) (syncsched.Aligned, error) {
	if err := f(d); err != nil {
		return syncsched.Aligned{}, err
	}
	return (&fitter{timing: timing.Identity{}, verdict: timing.Trusted}).Align(ctx, inst, payload, tag, d)
}

// TestReplacedVideo_personMeanwhile: a timing somebody sets while the run measures
// another file of the same video stays, whatever the run finds.
func TestReplacedVideo_personMeanwhile(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		r.timing = timing.Config{Sync: true}
		r.provider("p", "en", "fr").answer(nil, cand(1, "en", sameRelease)).serve("ref-en-01", nil, srtBytes)
		held := verified(rank.Exact)
		held.Release = "Show.S01E01.720p.HDTV.x264-OTHER"
		item := episode(1)
		inst := r.seed(show, textTrack, item)[0]
		for _, lang := range []string{"en", "fr"} {
			r.deliver(inst, keyOf(t, show, item), stem(1)+"."+lang+".srt", mustTag(lang), language.Flags{}, held, language.Standard, time.Now().Add(-30*day))
		}
		r.replaceVideo(inst, newSize, textTrack)
		measured := 0
		r.aligner = fits(func(d timing.Decision) error {
			if d.Action == timing.Skip { // what the run found
				return nil
			}
			if measured++; measured != 2 {
				return syncsched.ErrDifferentCut
			}
			recs, err := r.db.Files(t.Context(), inst)
			if err != nil {
				t.Fatal(err)
			}
			en := recs[0]
			if _, err := r.writer.Retime(t.Context(), mediawrite.RefOf(en), mediawrite.Expectation{Generation: en.Generation, SHA256: en.Identity.SHA256}, timing.Shift{Ms: 2000}, nil, statedb.VideoStamp{}, 0); err != nil {
				t.Fatal(err)
			}
			return syncsched.ErrDifferentCut
		})
		r.mustRun(inst, statedb.Scan)
		b, err := os.ReadFile(filepath.Join(filepath.Dir(videoOf(t, r.db, inst)), stem(1)+".en.srt"))
		if err != nil || string(b) != movedText || measured < 2 {
			t.Errorf("after %d measurings the file is %q, %v; want the timing the person set", measured, b, err)
		}
	})
}

// TestReplacedVideo_nameComesLater: a source that names the new release after its file
// was there ends the trust the old name gave.
func TestReplacedVideo_nameComesLater(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.timing = timing.Config{Sync: true}
		const later = "Show.S01E01.720p.HDTV.x264-OTHER"
		r.provider("p", "en").answer(nil, cand(1, "en", otherFit))
		inst := r.seedHeld(nil, verified(rank.SameRelease), time.Now().Add(-30*day))
		r.aligner = &fitter{timing: timing.Identity{}, verdict: timing.Unverified}
		r.replaceVideo(inst, newSize, nil)
		r.pick(inst, statedb.Scan)
		if rec, _ := r.held(inst); rec.Provenance.Timing.Verdict != timing.Trusted {
			t.Fatalf("under the old name the verdict is %v, want trusted", rec.Provenance.Timing.Verdict)
		}
		r.rename(inst, later)
		time.Sleep(day) // the site was asked under the old name just now
		got := pickOf(t, r.pick(inst, statedb.Import), "en", language.Standard)
		if rec, _ := r.held(inst); rec.Provenance.Timing.Verdict != timing.Unverified || rec.Provenance.Fit != rank.Other {
			t.Errorf("under the new name the verdict is %v at fit %v, want unverified", rec.Provenance.Timing.Verdict, rec.Provenance.Fit)
		}
		if !slices.Equal(releases(got), []string{later}) {
			t.Errorf("ranked %v, want the subtitle of the new release", releases(got))
		}
	})
}

// rename has inst's source name another release for the same file.
func (r *rig) rename(inst statedb.InstanceID, release string) {
	r.t.Helper()
	path := videoOf(r.t, r.db, inst)
	for of, items := range r.listed {
		for i := range items {
			if items[i].VideoPath != path {
				continue
			}
			items[i].ReleaseName = release
			root := r.series[of.ref]
			if _, err := r.db.BeginRead(of.src, statedb.Scope{}).Report(r.t.Context(), &root, items); err != nil {
				r.t.Fatal(err)
			}
		}
	}
}
