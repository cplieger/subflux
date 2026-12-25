package search

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/media"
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
	chosen   = "chosen" // it would have been taken, but the settings say to save nothing
)

// take fetches the best of offers, the next if that is no good, and saves it.
func (e *Engine) take(ctx context.Context, r *run, w *want, offers []offer) (Outcome, error) {
	out := Outcome{Speech: w.Speech, Why: Nothing}
	if len(offers) > 0 {
		out.Why = cmp.Or(offers[0].why, Tried)
	}
	offers = slices.DeleteFunc(offers, func(o offer) bool { return !r.open(&o) })
	// One that was fetched before comes first: it is paid for, and somebody may have
	// looked at it.
	slices.SortStableFunc(offers, func(a, b offer) int { return first(r.fetched(&a), r.fetched(&b)) })
	for i := range offers[:min(len(offers), most)] {
		if !r.open(&offers[i]) {
			continue // the site listed it twice
		}
		var err error
		if out, err = e.try(ctx, r, w, &offers[i]); err != nil || out.Why == "" || out.unused() {
			return out, err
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
		text, err := e.fetch(ctx, r, o)
		if err != nil {
			why := e.notFetched(ctx, &t, err)
			r.tries[t.Site+"\x00"+t.Key] = t
			return no(why), ctx.Err()
		}
		t.Text = text
		if err := e.store.SetTry(context.WithoutCancel(ctx), &t); err != nil { // it is paid for
			return Outcome{}, err
		}
	}
	r.tries[t.Site+"\x00"+t.Key] = t
	out, err := e.use(ctx, r, w, o, &t)
	switch {
	case err != nil && ctx.Err() != nil:
		return Outcome{}, ctx.Err()
	case errors.Is(err, subsync.ErrDifferentCut):
		out = no(OtherCut)
	case errors.Is(err, errNoMember):
		out = no(NotCertain)
	case errors.Is(err, timing.ErrFormatUnsupported):
		out = no(Unreadable)
	case err != nil:
		e.log.Warn("a subtitle could not be saved", "site", t.Site, "error", err)
		out = no(NotSaved)
	}
	if out.unused() { // it was paid for and is good: if it is not saved in the end, the next search does it
		return out, nil
	}
	t.Text, t.Why = nil, string(out.Why)
	if out.Why == "" {
		t.Why = saved
	}
	r.tries[t.Site+"\x00"+t.Key] = t
	return out, e.store.SetTry(context.WithoutCancel(ctx), &t)
}

// unused reports whether what was fetched is good and not saved, or not yet.
func (o *Outcome) unused() bool { return o.Why == NotSaved || o.Waits || o.Why == LookOnly }

// use times what came for o and saves it.
func (e *Engine) use(ctx context.Context, r *run, w *want, o *offer, t *store.Try) (Outcome, error) {
	timed, tag, flags, err := e.fit(ctx, r, w, o, t.Text)
	switch {
	case err != nil:
		return Outcome{}, err
	case o.facts.EpisodeByNumber && timed.Verdict != timing.Verified && !r.chose:
		// Nothing but a number says that it is this episode, and there is nothing in
		// the video to check that with.
		return Outcome{}, errNoMember
	}
	m := &made{Timed: timed, tag: tag, flags: flags, site: t.Site, release: o.cand.Release}
	if r.who == "" && e.looksOnly() { // now, not when the search began
		return e.show(ctx, r, w, m)
	}
	return e.save(ctx, r, w, m)
}

func (e *Engine) looksOnly() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.set.LookOnly
}

// show keeps m for somebody to look at, and saves nothing beside the video.
func (e *Engine) show(ctx context.Context, r *run, w *want, m *made) (Outcome, error) {
	_, text, err := r.render(m)
	if err != nil {
		return Outcome{}, err
	}
	now := time.Now().UTC()
	err = e.store.SetChoice(ctx, &store.Choice{
		At: now, Video: r.video.Path, Version: r.video.Version, Speech: w.Speech, Of: r.video.Of, Site: m.site, Release: m.release, Text: text,
		Shift: align.ShiftOf(m.Timing), Checked: m.Verdict == timing.Verified,
	}, &store.Event{At: now, Speech: w.Speech, What: chosen, Site: m.site, Release: m.release, Of: r.video.Of})
	return Outcome{Speech: w.Speech, Site: m.site, Why: LookOnly}, err
}

// render is the text of m as it is saved.
func (r *run) render(m *made) (timing.Cues, []byte, error) {
	cues := m.Cues
	if !m.asIs {
		var err error
		if cues, err = timing.Clean(m.Cues, r.set.Clean, m.tag); err != nil {
			return cues, nil, err
		}
	}
	text, err := timing.Render(cues, m.Timing)
	return cues, text, err
}

// fetch asks the site for o, unless it is the archive of a season that was fetched
// a while ago for another episode.
func (e *Engine) fetch(ctx context.Context, r *run, o *offer) ([]byte, error) {
	if r.subject.kind == media.Episode {
		defer e.packs.alone(o.key)() // two episodes can want it at the same time
	}
	if text := e.packs.get(o.key); text != nil {
		return text, nil
	}
	if r.who != "" {
		ctx = site.First(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	text, err := o.site.Fetch(ctx, o.cand.Ref)
	if err == nil && r.subject.kind == media.Episode {
		e.packs.put(o.key, text)
	}
	return text, err
}

// notFetched notes what became of t. What was never sent is forgotten; what the
// site has no more stays; and where nobody knows whether the site counted it, it
// is not asked for again for a while.
func (e *Engine) notFetched(ctx context.Context, t *store.Try, err error) Why {
	e.log.Info("a site did not hand out a subtitle", "site", t.Site, "error", err)
	ctx = context.WithoutCancel(ctx)
	why := SiteFailed
	f, known := errors.AsType[*provider.Failure](err)
	if known && (f.Kind == provider.NotFound || f.Kind == provider.Permanent && !f.Spent()) {
		why = GoneThere
	}
	t.Why = string(why)
	if known && f.Paused != nil {
		err = e.store.DropTry(ctx, t)
	} else {
		err = e.store.SetTry(ctx, t)
	}
	if err != nil {
		e.log.Error("what a site answered could not be stored", "error", err)
	}
	return why
}

var errNoMember = errors.New("nothing in it is surely the right subtitle")

// fit takes the subtitle out of what the site sent and times it.
func (e *Engine) fit(ctx context.Context, r *run, w *want, o *offer, sent []byte) (align.Timed, language.Tag, language.Flags, error) {
	flags := o.cand.Flags
	text, err := archive.Decompress(sent)
	if err != nil {
		return align.Timed{}, language.Tag{}, flags, timing.ErrFormatUnsupported
	}
	one, err := archive.Extract(text, func(names []string) (int, error) {
		var i int
		if r.subject.kind == media.Episode {
			i, o.facts.EpisodeByNumber = w.episode(&r.subject, o.cand, names, r.query.Video, r.chose)
		} else {
			i = w.member(r.subject.titles, o.cand, names, r.chose)
		}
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
	asIs   bool // nothing of its text is changed
}

// replaced are the subtitles that make room for one a person chose: ours for the
// same want, unless a person chose them.
func (r *run) replaced(w *want) []store.Must {
	var out []store.Must
	for i := range r.video.Files {
		f := &r.video.Files[i]
		if r.chose && f.Ours != nil && !f.Waits && f.Ours.Speech == w.Speech && !f.Ours.ByHand && !r.locked(w) {
			out = append(out, store.Must{Path: f.Path, SHA256: f.Ours.SHA256})
		}
	}
	return out
}

func (r *run) locked(w *want) bool {
	return slices.ContainsFunc(r.video.Wants, func(v library.Want) bool { return v.Speech == w.Speech && v.Locked })
}

// save puts m beside the video under a free name, with its record and a line in
// the history. One that a person chose is locked.
func (e *Engine) save(ctx context.Context, r *run, w *want, m *made) (Outcome, error) {
	cues, text, err := r.render(m)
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
	p := r.plan(w, m, speech, text)
	p.After.Shift = align.ShiftOf(m.Timing)
	name := subtitlefile.Name{Tag: m.tag, Flags: m.flags, Ext: subtitlefile.ExtOf(cues.Format())}
	for again := false; ; again = true {
		if err := e.place(p, name, speech == w.Speech); err != nil {
			return Outcome{}, err
		}
		err := e.disk.Do(ctx, p)
		if _, lerr := e.lib.Look(context.WithoutCancel(ctx), folderOf(p.Path)); lerr != nil {
			e.log.Warn("the folder of a new subtitle could not be looked at", "error", lerr)
		}
		switch {
		case err == nil:
			if derr := e.store.DropChoice(context.WithoutCancel(ctx), p.Video, w.Speech); derr != nil {
				e.log.Warn("a choice that was looked at could not be forgotten", "error", derr)
			}
			return Outcome{Speech: w.Speech, Path: p.Path, Site: m.site}, nil
		case errors.Is(err, disk.ErrWaits):
			return Outcome{Speech: w.Speech, Path: p.Path, Site: m.site, Why: WaitsDisk, Waits: true}, nil
		case errors.Is(err, disk.ErrTaken) && !again: // since the look
		default:
			return Outcome{}, err
		}
	}
}

// plan is the save of text, still without a path.
func (r *run) plan(w *want, m *made, speech store.Speech, text []byte) *store.Plan {
	now, sum := time.Now().UTC(), disk.Sum(text)
	line := store.Event{At: now, Speech: speech, What: saved, Site: m.site, Release: m.release, Of: r.video.Of, ByHand: r.chose}
	failed := line
	failed.What = notSaved
	p := &store.Plan{
		At: now, SHA256: sum, Job: store.Save, Video: r.video.Path, Text: text, For: r.video.Of,
		Tell: []store.Event{line}, Failed: []store.Event{failed}, Lock: w.Speech, Inform: r.set.Inform, Removes: r.replaced(w),
		After: &store.Subtitle{
			Saved: now, Version: r.video.Version, Speech: speech, Video: r.video.Path, Site: m.site, Release: m.release,
			SHA256: sum, Size: int64(len(text)), ByHand: m.byHand || r.chose, Doubtful: m.Verdict == timing.Unverified,
		},
	}
	if r.chose {
		p.LockBy = r.who
	}
	return p
}

// place gives p a free name, or that of the one file it replaces by its like.
func (e *Engine) place(p *store.Plan, name subtitlefile.Name, like bool) error {
	folder := e.lib.Folder(p.Video)
	if folder == nil {
		return disk.ErrAway
	}
	path, err := folder.Free(p.Video, name)
	if err != nil {
		return err
	}
	if len(p.Removes) == 1 && filepath.Ext(p.Removes[0].Path) == name.Ext.String() && like {
		path = p.Removes[0].Path
	}
	p.Path, p.After.Path, p.Tell[0].Path = path, path, path
	return nil
}
