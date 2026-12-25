// Package align times a subtitle against its video: against a text track in it,
// and where that says nothing, against what is spoken.
package align

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
	"github.com/cplieger/subflux/internal/subsync/vad"
	"github.com/cplieger/subflux/internal/timing"
)

// textCodecs are the tracks that hold text, which ffmpeg can hand out.
var textCodecs = []string{srt, "ass", "ssa", "webvtt", "mov_text"}

const srt = "srt"

// keptTracks is how many tracks that were read out stay in memory: a video is
// often timed again at once, for a second language or a second candidate.
const keptTracks = 32

// Aligner times one subtitle after another, since each takes a whole processor.
type Aligner struct {
	store *store.Store
	disk  *disk.Disk
	log   *slog.Logger
	slot  chan struct{}
	run   ffmpeg.Runner
	kept  []kept // the latest last
	mu    sync.Mutex
}

type kept struct {
	spans   []subsync.Span
	version store.Version
	video   string
	track   int
}

// New is an Aligner.
func New(st *store.Store, d *disk.Disk, log *slog.Logger) *Aligner {
	return &Aligner{store: st, disk: d, log: log, slot: make(chan struct{}, 1)}
}

// Timed is a subtitle and the timing that fits it to a video.
type Timed struct {
	Timing timing.Timing
	Cues   timing.Cues
	timing.Outcome
}

// task is one subtitle to time.
type task struct {
	file   *os.File // the video
	video  string   // its path
	v      store.Version
	spoken []subsync.Span // when somebody speaks by the subtitle
	tag    language.Tag
	how    timing.Action
	below  subsync.Fallback // what becomes of a fit that is not certain
}

// Align reads text and times it as how says. A subtitle for another cut is
// [subsync.ErrDifferentCut], a text no parser reads
// [timing.ErrFormatUnsupported]. Where nothing could verify the timing, also
// after a failure of ffmpeg, the subtitle comes back as it was, Unverified.
func (a *Aligner) Align(ctx context.Context, video string, text []byte, tag language.Tag, how timing.Decision) (Timed, error) {
	return a.time(ctx, video, text, how, &task{video: video, tag: tag, how: how.Action, below: subsync.AtIdentity})
}

// Measure is Align for a person who decides: what it found comes back also where
// it is not certain.
func (a *Aligner) Measure(ctx context.Context, video string, text []byte, tag language.Tag, how timing.Action) (Timed, error) {
	return a.time(ctx, video, text, timing.Decision{Action: how}, &task{video: video, tag: tag, how: how, below: subsync.AtFit})
}

func (a *Aligner) time(ctx context.Context, video string, text []byte, how timing.Decision, t *task) (Timed, error) {
	cues, err := timing.ParseCues(text)
	if err != nil {
		return Timed{}, err
	}
	out := Timed{Cues: cues, Timing: timing.Identity{}, Decision: how, Verdict: timing.Trusted}
	if how.Action == timing.Skip {
		return out, nil
	}
	select {
	case a.slot <- struct{}{}:
		defer func() { <-a.slot }()
	case <-ctx.Done():
		return Timed{}, ctx.Err()
	}
	got := result{timing: timing.Identity{}, verdict: timing.Unverified}
	if t.file, t.v, err = a.disk.Open(video); err == nil {
		defer t.file.Close()
		t.spoken = subsync.DialogueSpans(cues)
		got, err = a.fit(ctx, t)
	}
	switch {
	case ctx.Err() != nil:
		return Timed{}, ctx.Err()
	case errors.Is(err, subsync.ErrDifferentCut):
		return Timed{}, subsync.ErrDifferentCut
	case err != nil:
		a.log.Warn("the timing of a subtitle could not be checked", "error", err)
	}
	out.Timing, out.Verdict, out.OffsetMs = got.timing, got.verdict, timing.OffsetMs(got.timing)
	out.Confidence, out.Method = got.fit.Confidence, got.fit.Method
	return out, nil
}

// result is how a subtitle fits a video.
type result struct {
	timing  timing.Timing
	fit     subsync.Result
	verdict timing.Verdict
}

// settle is what is made of fit.
func (t *task) settle(fit *subsync.Result) (result, error) {
	tm, verdict, err := subsync.Settle(fit, false, t.below)
	return result{tm, *fit, verdict}, err
}

// fit is the best that could be made of the video. An error beside a result that
// is Unverified is what kept it from being better.
func (a *Aligner) fit(ctx context.Context, t *task) (result, error) {
	out, ref, err := a.byTexts(ctx, t)
	if errors.Is(err, subsync.ErrDifferentCut) || errors.Is(err, ffmpeg.ErrUnavailable) || ctx.Err() != nil {
		return out, err
	}
	if out.verdict == timing.Verified || t.how != timing.ReferenceThenAudio {
		return out, err
	}
	heard, herr := a.bySound(ctx, t, ref)
	if herr != nil || heard.fit.Method == timing.MethodNone || out.fit.Method != timing.MethodNone && heard.verdict != timing.Verified {
		return out, errors.Join(err, herr)
	}
	return heard, err
}

// byTexts fits t to the text tracks of the video, one after another until one
// verifies it. ref is one that can tell of another cut. An error is the last one,
// and there can be a result beside it.
func (a *Aligner) byTexts(ctx context.Context, t *task) (out result, ref []subsync.Span, err error) {
	out = result{timing: timing.Identity{}, verdict: timing.Unverified}
	tracks, _, err := a.store.TracksOf(ctx, t.video, t.v)
	if err != nil {
		return out, nil, err
	}
	for _, track := range references(tracks.List, t.tag) {
		spans, serr := a.spans(ctx, t, track)
		if serr != nil {
			err = serr
			continue
		}
		got, ferr := t.byText(ctx, spans)
		if ferr != nil {
			return out, ref, ferr
		}
		if got.fit.Measured { // else it says nothing of the cut
			ref = spans
		}
		if got.verdict == timing.Verified || out.fit.Method == timing.MethodNone {
			out = got
		}
		if out.verdict == timing.Verified {
			return out, ref, nil
		}
	}
	return out, ref, err
}

// byText fits t to ref, a text track of the video.
func (t *task) byText(ctx context.Context, ref []subsync.Span) (result, error) {
	upTo := subsync.MaxModel
	if t.how == timing.RigidReference {
		upTo = min(upTo, subsync.ModelLinear)
	}
	fit, err := subsync.AlignReference(ctx, ref, t.spoken, upTo)
	if err != nil {
		return result{timing: timing.Identity{}, verdict: timing.Unverified}, err
	}
	return t.settle(&fit)
}

// bySound fits t to when somebody speaks in the video. ref tells of another cut,
// if there is one.
func (a *Aligner) bySound(ctx context.Context, t *task, ref []subsync.Span) (result, error) {
	llr, err := a.listen(ctx, t.file)
	if err != nil || len(llr) == 0 {
		return result{}, err
	}
	fit, err := subsync.AlignAudio(ctx, subsync.Speech{LLR: llr}, ref, t.spoken, int64(len(llr))*vad.FrameSamples/8)
	if err != nil || fit.Method == timing.MethodNone {
		return result{}, err
	}
	return t.settle(&fit)
}

// listen says for each hundredth of a second of the first sound track how likely
// somebody speaks.
func (a *Aligner) listen(ctx context.Context, video *os.File) ([]float64, error) {
	d := vad.NewDetector()
	var llr []float64
	err := a.run.PCM(ctx, video, subsync.MaxAudioFrames, func(frame []int16) error {
		llr = append(llr, d.LLR(frame))
		return nil
	})
	return llr, err
}

// spans is when somebody speaks by a text track of the video.
func (a *Aligner) spans(ctx context.Context, t *task, track *store.Track) ([]subsync.Span, error) {
	if spans := a.remembered(t.video, t.v, track.Index); spans != nil {
		return spans, nil
	}
	// The styles of ASS and SSA tell signs from speech, so those stay as they are.
	doc, err := a.run.ExtractSubtitle(ctx, t.file, track.Index, track.Codec == "ass" || track.Codec == "ssa")
	if err != nil {
		return nil, err
	}
	cues, err := timing.ParseCues(doc)
	if err != nil {
		return nil, fmt.Errorf("read text track %d of a video: %w", track.Index, err)
	}
	spans := subsync.DialogueSpans(cues)
	a.remember(kept{spans, t.v, t.video, track.Index})
	return spans, nil
}

// references are the two best text tracks to go by. One in the language of the
// subtitle is none: it can be the same text, with the same fault.
func references(tracks []store.Track, tag language.Tag) []*store.Track {
	var out []*store.Track
	for i := range tracks {
		t := &tracks[i]
		have, _ := language.Parse(t.Lang)
		if !t.Sound && slices.Contains(textCodecs, t.Codec) && (language.Policy{}).Grade(tag, have).Closeness > language.SameLanguage {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, before)
	return out[:min(len(out), 2)]
}

// before puts whole dialogue before the few foreign lines, SRT before the others,
// and the plain one before the one for the deaf.
func before(a, b *store.Track) int {
	last := func(is, other bool) int {
		switch {
		case is == other:
			return 0
		case is:
			return 1
		}
		return -1
	}
	return cmp.Or(
		last(a.Kind == library.Forced, b.Kind == library.Forced),
		last(a.Codec != srt, b.Codec != srt),
		last(a.Kind == library.SDH, b.Kind == library.SDH),
		cmp.Compare(a.Index, b.Index),
	)
}

func (a *Aligner) remembered(video string, v store.Version, track int) []subsync.Span {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, k := range a.kept {
		if k.video == video && k.version.Same(v) && k.track == track {
			return k.spans
		}
	}
	return nil
}

func (a *Aligner) remember(k kept) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.kept) == keptTracks {
		a.kept = slices.Delete(a.kept, 0, 1)
	}
	a.kept = append(a.kept, k)
}

// ShiftOf is t for the record of a subtitle: with it the times of the original
// come back from the file.
func ShiftOf(t timing.Timing) store.Shift {
	s := store.Shift{Offset: time.Duration(timing.OffsetMs(t)) * time.Millisecond}
	if l, ok := t.(timing.Linear); ok {
		s.Rate = l.Scale
	}
	return s
}
