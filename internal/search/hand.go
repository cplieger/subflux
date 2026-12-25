package search

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/timing"
)

func folderOf(path string) string { return filepath.Dir(path) }

var (
	// ErrNoOffer is a number of an offer that is not known, or no more.
	ErrNoOffer = errors.New("there is no such offer, or it is too old")
	// ErrLanguage is a language or kind nobody can search for.
	ErrLanguage = errors.New("this is no language of a subtitle")
)

const (
	// listed is how many offers a person is shown at most, and valid how long
	// each can be taken.
	listed = 50
	valid  = 30 * time.Minute
	// heldMost bounds the offers of everybody together.
	heldMost = 5000
)

// Offer is a candidate as a person sees it.
type Offer struct {
	ID      string
	Site    string
	Release string
	store.Speech
	Fit     string // how near its release is to that of the video
	Why     Why    // why it would not be taken without a person, empty if it would
	Before  string // what became of it for this video before, empty if it was not tried
	Machine bool   // translated by a machine
}

// Answer is how a site answered a person.
type Answer struct {
	Until time.Time // when a site that rests is asked again
	Site  string
	State AnswerState
	Text  string // what went wrong, or what the site lacks
	Count int    // how many offers of it are listed
	Out   int    // how many are not: for another title, kind or language, or too many
}

// AnswerState is how a site answered, a word of a fixed list.
type AnswerState string

// The states of an answer.
const (
	Answered AnswerState = "answered"
	Resting  AnswerState = "resting"
	Refused  AnswerState = "key_refused"
	Broken   AnswerState = "failed"
	NotAsked AnswerState = "not_asked"
)

// held is an offer somebody can take.
type held struct {
	offer
	until   time.Time
	version store.Version
	video   string
	who     string
	want    want
}

// Offers asks every site for one language and kind of the video at path, and
// lists what they have, the best first. Only who can take one of them.
func (e *Engine) Offers(ctx context.Context, t *store.Title, path string, s store.Speech, who string) ([]Offer, []Answer, error) {
	w := wantOf(s)
	if w.tag == (language.Tag{}) {
		return nil, nil, ErrLanguage
	}
	defer e.alone(path)()
	r, err := e.begin(ctx, t, path, who)
	if err != nil {
		return nil, nil, err
	}
	err = e.readOrders(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	var asks []*ask
	for i := range r.set.Sites.List {
		s := &r.set.Sites.List[i]
		a := &ask{site: s}
		if s.Entry.Kinds == nil || slices.Contains(s.Entry.Kinds, r.subject.kind) {
			a.langs = r.set.Languages.ManualQuery(w.tag, s.Entry.Languages.Tags())
		}
		asks = append(asks, a)
	}
	e.ask(ctx, r, asks)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	found := r.offers(&w, asks)
	found = found[:min(len(found), listed)]
	answers := make([]Answer, len(asks))
	for i, a := range asks {
		answers[i] = answerOf(a)
		for j := range found {
			if found[j].site == a.site {
				answers[i].Count++
			}
		}
		answers[i].Out = len(a.cands) - answers[i].Count
	}
	return e.hold(r, &w, found), answers, nil
}

func answerOf(a *ask) Answer {
	out := Answer{Site: string(a.site.Entry.ID), State: Answered}
	f, known := errors.AsType[*provider.Failure](a.err)
	skipped, lacks := errors.AsType[*provider.Skipped](a.err)
	switch {
	case len(a.langs) == 0:
		out.State = NotAsked
	case a.err == nil:
	case lacks:
		out.State, out.Text = NotAsked, skipped.Cause.String()
	case known && f.Paused != nil && f.Paused.Code == site.Stopped, known && f.Kind == provider.Auth:
		out.State = Refused
	case known && f.Paused != nil:
		out.State, out.Until = Resting, f.Paused.Until
	default:
		out.State, out.Text = Broken, a.err.Error()
	}
	return out
}

// hold keeps offers for whoever asked and names them.
func (e *Engine) hold(r *run, w *want, found []offer) []Offer {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	for id, h := range e.offers {
		if now.After(h.until) || len(e.offers) > heldMost {
			delete(e.offers, id)
		}
	}
	out := make([]Offer, len(found))
	for i := range found {
		o := &found[i]
		id := rand.Text()
		e.offers[id] = &held{offer: *o, until: now.Add(valid), version: r.video.Version, video: r.video.Path, who: r.who, want: *w}
		fit, _ := o.fit.MarshalText()
		out[i] = Offer{
			ID: id, Site: string(o.site.Entry.ID), Release: o.cand.Release, Fit: string(fit), Why: o.why, Machine: o.cand.MachineTranslated,
			Lang: o.cand.Lang.String(), Kind: w.Kind,
		}
		if t, was := r.tried(o); was {
			out[i].Before = t.Why
		}
	}
	return out
}

// Take saves an offer who was shown for the video at path of t, whatever speaks
// against it, and locks it: a person chose it.
func (e *Engine) Take(ctx context.Context, t *store.Title, path, id, who string) (Outcome, error) {
	e.mu.Lock()
	h := e.offers[id]
	e.mu.Unlock()
	if h == nil || h.who != who || h.video != path || time.Now().After(h.until) {
		return Outcome{}, ErrNoOffer
	}
	defer e.alone(path)()
	r, err := e.begin(ctx, t, path, who)
	if err != nil {
		return Outcome{}, err
	}
	r.chose = true
	if !h.version.Same(r.video.Version) { // it was offered for another video
		return Outcome{}, ErrNoOffer
	}
	if t, was := r.tried(&h.offer); was && t.Text == nil {
		delete(r.tries, t.Site+"\x00"+t.Key) // a person may pay for it again
	}
	out, err := e.try(ctx, r, &h.want, &h.offer)
	if err == nil && (out.Why == "" || out.Waits) {
		e.mu.Lock()
		delete(e.offers, id)
		e.mu.Unlock()
	}
	return out, err
}

// Upload saves text that a person brings, and locks it. It is taken as it is: no
// timing is changed.
func (e *Engine) Upload(ctx context.Context, t *store.Title, path string, s store.Speech, text []byte, who string) (Outcome, error) {
	w := wantOf(s)
	if w.tag == (language.Tag{}) {
		return Outcome{}, ErrLanguage
	}
	defer e.alone(path)()
	r, err := e.begin(ctx, t, path, who)
	if err != nil {
		return Outcome{}, err
	}
	r.chose = true
	cues, err := timing.ParseCues(text)
	if err != nil {
		return Outcome{}, err
	}
	m := &made{tag: w.tag, flags: w.variant.Flags(), byHand: true, asIs: true}
	m.Cues, m.Timing, m.Verdict = cues, timing.Identity{}, timing.Trusted
	return e.save(ctx, r, &w, m)
}
