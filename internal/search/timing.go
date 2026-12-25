package search

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/timing"
)

// ErrNoOriginal is a subtitle whose timing nobody changed.
var ErrNoOriginal = errors.New("the timing of this subtitle was never changed")

// Words of the history for a change of the timing.
const (
	timed    = "timed"
	original = "original_timing"
)

// Proposal is how a subtitle would fit its video better: each time t becomes
// t times Rate plus Offset.
type Proposal struct {
	Offset time.Duration
	Rate   float64
	Sure   bool // it was verified against the video
	Found  bool // false: there is nothing in the video to go by
}

// file is one subtitle beside a video, as the caller saw it.
type file struct {
	*run
	found disk.Found
	text  []byte
	cues  timing.Cues
	sum   string
}

// open reads the subtitle at path, which must be what the caller saw.
func (e *Engine) open(ctx context.Context, t *store.Title, video, path, sum, who string) (*file, error) {
	r, err := e.begin(ctx, t, video, who)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(r.video.Files, func(f disk.Found) bool { return f.Path == path })
	if i < 0 {
		return nil, disk.ErrChanged
	}
	f := &file{run: r, found: r.video.Files[i]}
	if f.text, f.sum, err = e.disk.Read(path); err != nil {
		return nil, err
	}
	if f.sum != sum {
		return nil, disk.ErrChanged
	}
	if strings.EqualFold(filepath.Ext(path), ".sub") { // half of a pair of files
		return nil, timing.ErrFormatUnsupported
	}
	if f.cues, err = timing.ParseCues(f.text); err != nil && f.found.Ours != nil && f.found.Ours.Original != nil {
		err = nil // a change left nothing of it, and what it was is still there
	}
	return f, err
}

// Propose measures how the subtitle at path, whose content is known by sum, would
// fit the video better. It changes nothing.
func (e *Engine) Propose(ctx context.Context, t *store.Title, video, path, sum, who string) (Proposal, error) {
	f, err := e.open(ctx, t, video, path, sum, who)
	if err != nil {
		return Proposal{}, err
	}
	tag, _ := language.Parse(f.found.Lang)
	how := timing.ActionReference
	if f.set.Timing.AudioFallback {
		how = timing.ReferenceThenAudio
	}
	got, err := e.align.Measure(ctx, video, f.text, tag, how)
	if err != nil {
		return Proposal{}, err
	}
	s := align.ShiftOf(got.Timing)
	return Proposal{Offset: s.Offset, Rate: rateOf(s), Sure: got.Verdict == timing.Verified, Found: got.Method != timing.MethodNone}, nil
}

func rateOf(s store.Shift) float64 {
	if s.Rate == 0 {
		return 1
	}
	return s.Rate
}

// Retime changes the timing of the subtitle at path and locks it. One that was
// somebody else's is ours from then on, and its content is kept for the way back.
func (e *Engine) Retime(ctx context.Context, t *store.Title, video, path, sum string, offset time.Duration, rate float64, who string) error {
	defer e.alone(video)()
	f, err := e.open(ctx, t, video, path, sum, who)
	if err != nil {
		return err
	}
	text, err := timing.Render(f.cues, linear(offset, rate))
	if err != nil {
		return err
	}
	after := store.Subtitle{Saved: time.Now().UTC(), Speech: f.found.Speech, Path: path, Video: video, ByHand: true, Theirs: true, Original: f.text}
	if f.found.Ours != nil {
		after = *f.found.Ours
	}
	after.Shift = store.Shift{Offset: time.Duration(float64(after.Shift.Offset)*rate) + offset, Rate: rateOf(after.Shift) * rate}
	return e.rewrite(ctx, f, &after, text, timed)
}

// Original gives the subtitle at path the timing back that it had before anybody
// changed it, to a few thousandths of a second. Lines that a change had moved to
// before the start of the video do not come back, unless the file was somebody's
// own.
func (e *Engine) Original(ctx context.Context, t *store.Title, video, path, sum, who string) error {
	defer e.alone(video)()
	f, err := e.open(ctx, t, video, path, sum, who)
	if err != nil {
		return err
	}
	if f.found.Ours == nil || f.found.Ours.Shift == (store.Shift{}) && f.found.Ours.Original == nil {
		return ErrNoOriginal
	}
	after := *f.found.Ours
	text := after.Original
	if text == nil {
		rate := rateOf(after.Shift)
		if text, err = timing.Render(f.cues, linear(time.Duration(-float64(after.Shift.Offset)/rate), 1/rate)); err != nil {
			return err
		}
	}
	after.Shift, after.Original = store.Shift{}, nil
	return e.rewrite(ctx, f, &after, text, original)
}

func linear(offset time.Duration, rate float64) timing.Timing {
	return timing.Canonical(timing.Linear{Scale: rate, OffsetMs: offset.Round(time.Millisecond).Milliseconds()})
}

// rewrite replaces the content of f by text, for the person who asked.
func (e *Engine) rewrite(ctx context.Context, f *file, after *store.Subtitle, text []byte, what string) error {
	now := time.Now().UTC()
	if after.Shift.Rate == 1 {
		after.Shift.Rate = 0
	}
	after.SHA256, after.Size, after.Version, after.Doubtful = disk.Sum(text), int64(len(text)), f.video.Version, false
	err := e.disk.Do(ctx, &store.Plan{
		At: now, Job: store.Retime, Path: f.found.Path, SHA256: f.sum, Video: f.video.Path, After: after, Text: text, For: f.video.Of,
		Tell:   []store.Event{{At: now, Speech: after.Speech, What: what, Path: f.found.Path, Site: after.Site, Release: after.Release, Of: f.video.Of, ByHand: true}},
		LockBy: f.who, Lock: after.Speech, Inform: f.set.Inform,
	})
	if _, lerr := e.lib.Look(context.WithoutCancel(ctx), folderOf(f.found.Path)); lerr != nil {
		e.log.Warn("the folder of a subtitle could not be looked at", "error", lerr)
	}
	return err
}
