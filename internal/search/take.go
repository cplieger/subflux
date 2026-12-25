package search

import (
	"context"
	"errors"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subtitlefile"
	"github.com/cplieger/subflux/internal/timing"
)

// most is how many candidates are fetched for one want in one search.
const most = 3

// Words of the history.
const (
	saved    = "saved"
	notSaved = "not_saved"
)

// take fetches the best of offers, the next if that is no good, and saves it.
func (e *Engine) take(ctx context.Context, r *run, w *want, offers []offer) (Outcome, error) {
	out := Outcome{Speech: w.Speech, Why: Nothing}
	fetched := 0
	for i := range offers {
		o := &offers[i]
		if !r.open(o) {
			switch {
			case out.Why != Nothing:
			case o.why != "":
				out.Why = o.why
			default:
				out.Why = Tried
			}
			continue
		}
		if fetched == most {
			break
		}
		if r.set.LookOnly {
			return Outcome{Speech: w.Speech, Site: string(o.site.Entry.ID), Why: LookOnly}, nil
		}
		fetched++
		got, err := e.try(ctx, r, w, o)
		if err != nil {
			return out, err
		}
		if out = got; out.Why == "" || out.Waits || out.Why == NotSaved {
			return out, nil
		}
	}
	return out, nil
}

// try fetches one candidate, times it and saves it. Its error is the memory's or
// the context's; what the site or the subtitle is to blame for is in the Outcome.
func (e *Engine) try(ctx context.Context, r *run, w *want, o *offer) (Outcome, error) {
	no := func(why Why) Outcome {
		return Outcome{Speech: w.Speech, Site: string(o.site.Entry.ID), Why: why}
	}
	t, had := r.tried(o)
	if !had || t.Text == nil {
		// Written down before it is asked for: after a kill it counts as used.
		t = store.Try{At: time.Now().UTC(), Video: r.video.Path, Site: string(o.site.Entry.ID), Key: o.key, Version: r.video.Version}
		if err := e.store.SetTry(ctx, &t); err != nil {
			return Outcome{}, err
		}
		text, err := fetch(ctx, r, o)
		if err != nil {
			return no(e.notFetched(ctx, &t, err)), ctx.Err()
		}
		t.Text = text
		if err := e.store.SetTry(ctx, &t); err != nil {
			return Outcome{}, err
		}
	}
	r.tries[t.Site+"\x00"+t.Key] = t
	timed, tag, flags, err := e.fit(ctx, r, w, o, t.Text)
	if ctx.Err() != nil {
		return Outcome{}, ctx.Err()
	}
	var out Outcome
	if err == nil {
		out, err = e.save(ctx, r, w, &made{
			Timed: timed, tag: tag, flags: flags, site: t.Site, release: o.cand.Release,
		})
	}
	switch {
	case errors.Is(err, subsync.ErrDifferentCut):
		out = no(OtherCut)
	case errors.Is(err, timing.ErrFormatUnsupported), errors.Is(err, errNoMember):
		out = no(Unreadable)
	case err != nil:
		e.log.Warn("a subtitle could not be saved", "site", t.Site, "error", err)
		out = no(NotSaved)
	}
	if out.Why == NotSaved { // it was paid for and is good: the next search saves it
		return out, nil
	}
	t.Text, t.Why = nil, string(out.Why)
	if out.Why == "" || out.Waits {
		t.Why = saved
	}
	r.tries[t.Site+"\x00"+t.Key] = t
	return out, e.store.SetTry(context.WithoutCancel(ctx), &t)
}

func fetch(ctx context.Context, r *run, o *offer) ([]byte, error) {
	if r.who != "" {
		ctx = site.First(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	return o.site.Fetch(ctx, o.cand.Ref)
}

// notFetched notes what became of t. Only what another day can change is asked
// for again.
func (e *Engine) notFetched(ctx context.Context, t *store.Try, err error) Why {
	e.log.Info("a site did not hand out a subtitle", "site", t.Site, "error", err)
	ctx = context.WithoutCancel(ctx)
	f, known := errors.AsType[*provider.Failure](err)
	why, keep := SiteFailed, false
	switch {
	case known && f.Paused != nil: // nothing was sent
	case known && (f.Kind == provider.NotFound || f.Kind == provider.Permanent && !f.Spent()):
		why, keep = GoneThere, true
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		keep = true // nobody knows whether the site counted it
	}
	if keep {
		t.Why = string(why)
		err = e.store.SetTry(ctx, t)
	} else {
		err = e.store.DropTry(ctx, t)
	}
	if err != nil {
		e.log.Error("what a site answered could not be stored", "error", err)
	}
	return why
}

var errNoMember = errors.New("the archive holds no such subtitle")

// fit takes the subtitle out of what the site sent and times it.
func (e *Engine) fit(ctx context.Context, r *run, w *want, o *offer, sent []byte) (align.Timed, language.Tag, language.Flags, error) {
	flags := o.cand.Flags
	text, err := archive.Decompress(sent)
	if err != nil {
		return align.Timed{}, language.Tag{}, flags, timing.ErrFormatUnsupported
	}
	one, err := archive.Extract(text, func(names []string) (int, error) {
		i := w.member(r.subject.titles, o.cand, names)
		if i < 0 {
			return 0, errNoMember
		}
		flags = provider.Flags(flags, r.subject.titles, names[i])
		return i, nil
	})
	switch {
	case errors.Is(err, archive.ErrNotArchive):
		one = text
	case err != nil:
		return align.Timed{}, language.Tag{}, flags, errNoMember
	}
	timed, err := e.align.Align(ctx, r.video.Path, one, o.cand.Lang, timing.Plan(o.facts, w.variant, r.set.Timing))
	return timed, o.cand.Lang, flags, err
}

// made is a subtitle that is ready to be saved.
type made struct {
	site    string
	release string
	align.Timed
	tag    language.Tag
	flags  language.Flags
	byHand bool
}

// save puts m beside the video under a free name, with its record and a line in
// the history. One that a person chose is locked.
func (e *Engine) save(ctx context.Context, r *run, w *want, m *made) (Outcome, error) {
	cues, err := timing.Clean(m.Cues, r.set.Clean, m.tag)
	if err != nil {
		return Outcome{}, err
	}
	text, err := timing.Render(cues, m.Timing)
	if err != nil {
		return Outcome{}, err
	}
	speech := store.Speech{Lang: m.tag.String()}
	switch {
	case m.flags.Forced:
		speech.Kind = library.Forced
	case m.flags.HI:
		speech.Kind = library.SDH
	}
	now := time.Now().UTC()
	sub := store.Subtitle{
		Saved: now, Version: r.video.Version, Speech: speech, Video: r.video.Path, Site: m.site, Release: m.release,
		SHA256: disk.Sum(text), Size: int64(len(text)), Shift: align.ShiftOf(cues, m.Timing), ByHand: m.byHand, Doubtful: m.Verdict == timing.Unverified,
	}
	line := store.Event{At: now, Speech: speech, What: saved, Site: m.site, Release: m.release, Of: r.video.Of, ByHand: r.chose}
	lock := ""
	if r.chose {
		lock = r.who
	}
	failed := line
	failed.What = notSaved
	name := subtitlefile.Name{Tag: m.tag, Flags: m.flags, Ext: subtitlefile.ExtOf(cues.Format())}
	for again := false; ; again = true {
		folder := e.lib.Folder(r.video.Path)
		if folder == nil {
			return Outcome{}, disk.ErrAway
		}
		path, err := folder.Free(r.video.Path, name)
		if err != nil {
			return Outcome{}, err
		}
		sub.Path, line.Path = path, path
		p := &store.Plan{
			At: now, Path: path, SHA256: sub.SHA256, Job: store.Save, Video: r.video.Path, After: &sub, Text: text, For: r.video.Of,
			Tell: []store.Event{line}, Failed: []store.Event{failed}, LockBy: lock, Inform: r.set.Inform,
		}
		err = e.disk.Do(ctx, p)
		if _, lerr := e.lib.Look(context.WithoutCancel(ctx), folderOf(path)); lerr != nil {
			e.log.Warn("the folder of a new subtitle could not be looked at", "error", lerr)
		}
		switch {
		case err == nil:
			return Outcome{Speech: w.Speech, Path: path, Site: m.site}, nil
		case errors.Is(err, disk.ErrWaits):
			return Outcome{Speech: w.Speech, Path: path, Site: m.site, Why: WaitsDisk, Waits: true}, nil
		case errors.Is(err, disk.ErrTaken) && !again: // since the look
		default:
			return Outcome{}, err
		}
	}
}
