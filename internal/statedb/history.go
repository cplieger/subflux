package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/timing"
)

// RunID names one search run, which numbers its attempts from 1.
type RunID [16]byte

// Provenance is where a file of ours came from and how its timing was decided. A
// person's upload is Manual and Uploaded with no Provider, and is matched and
// fitted by nothing.
type Provenance struct {
	Provider, Release string
	Timing            timing.Outcome
	Facts             rank.Facts
	MatchedBy         rank.MatchedBy
	Fit               rank.Fit
	Manual            bool
	Uploaded          bool
	MachineTranslated bool
}

// Download is one try of a run for a video's episodes, delivered or not. Refusal
// is stored as given; Candidate tells one candidate from another with the same
// release name.
type Download struct {
	At         time.Time
	Target     language.Tag
	Refusal    string
	Items      []media.Key
	Provenance Provenance
	Attempt    int
	Inst       InstanceID
	Run        RunID
	Candidate  [32]byte
	// VideoSize is the size of the video it was tried for, 0 when that is not known.
	VideoSize int64
	Variant   language.Variant
	Delivered bool
}

// tryFacts is what no query asks of a try, as JSON. The numbers are those of
// rank and timing.
type tryFacts struct {
	Form     int
	Origin   origin
	Run      RunID
	Attempt  int
	Instance InstanceID `json:",omitzero"`
	// VideoSize is Download's.
	VideoSize int64 `json:",omitempty"`
}

// origin is a Provenance as JSON.
type origin struct {
	Provider, Release             string `json:",omitempty"`
	MatchedBy, Fit                uint8  `json:",omitempty"`
	Manual, Uploaded, Machine     bool   `json:",omitempty"`
	Source, Group, Service        uint8  `json:",omitempty"`
	Cut, Rate                     uint8  `json:",omitempty"`
	Hash, Early, Pack, ByNumber   bool   `json:",omitempty"`
	Confidence                    float64
	OffsetMs                      int64 `json:",omitempty"`
	Action, Skip, Method, Verdict uint8 `json:",omitempty"`
}

func originOf(p *Provenance) origin {
	f, o := &p.Facts, &p.Timing
	return origin{
		Provider: p.Provider, Release: p.Release, MatchedBy: uint8(p.MatchedBy), Fit: uint8(p.Fit), Manual: p.Manual, Uploaded: p.Uploaded, Machine: p.MachineTranslated,
		Source: uint8(f.Source), Group: uint8(f.Group), Service: uint8(f.Service), Cut: uint8(f.Cut), Rate: uint8(f.Rate),
		Hash: f.Hash, Early: f.PreRelease, Pack: f.SeasonPack, ByNumber: f.EpisodeByNumber,
		Confidence: o.Confidence, OffsetMs: o.OffsetMs, Action: uint8(o.Decision.Action), Skip: uint8(o.Decision.Skip), Method: uint8(o.Method), Verdict: uint8(o.Verdict),
	}
}

func (o *origin) provenance() Provenance {
	return Provenance{
		Provider: o.Provider, Release: o.Release, MatchedBy: rank.MatchedBy(o.MatchedBy), Fit: rank.Fit(o.Fit), Manual: o.Manual, Uploaded: o.Uploaded, MachineTranslated: o.Machine,
		Facts: rank.Facts{
			Source: rank.Tri(o.Source), Group: rank.Tri(o.Group), Service: rank.Tri(o.Service), Cut: rank.Tri(o.Cut), Rate: rank.Tri(o.Rate),
			Hash: o.Hash, PreRelease: o.Early, SeasonPack: o.Pack, EpisodeByNumber: o.ByNumber,
		},
		Timing: timing.Outcome{
			Confidence: o.Confidence, OffsetMs: o.OffsetMs, Decision: timing.Decision{Action: timing.Action(o.Action), Skip: timing.SkipReason(o.Skip)},
			Method: timing.Method(o.Method), Verdict: timing.Verdict(o.Verdict),
		},
	}
}

var errNoItems = errtext.New("a download names no item")

// RecordAttempts adds ds to the history as tries that brought nothing. One that
// was delivered is EndDeliver's to record.
func (s *Store) RecordAttempts(ctx context.Context, ds []Download) error {
	for i := range ds {
		if ds[i].Delivered {
			return errtext.New("a delivered attempt is recorded by its delivery, not as an attempt")
		}
		if len(ds[i].Items) == 0 {
			return errNoItems
		}
	}
	if len(ds) == 0 {
		return nil
	}
	return s.save(ctx, "record the tries", func(ctx context.Context, tx *sqlitestore.Tx) error { return addTries(ctx, tx, ds) })
}

// kindOf is that of items, which one video holds; a try without any counts as one for
// episodes.
func kindOf(items []media.Key) media.Kind {
	if len(items) > 0 && !items[0].IsEpisode() {
		return media.Movie
	}
	return media.Episode
}

func addTries(ctx context.Context, tx *sqlitestore.Tx, ds []Download) error {
	for i := range ds {
		d := &ds[i]
		facts, err := json.Marshal(tryFacts{Form: form, Origin: originOf(&d.Provenance), Run: d.Run, Attempt: d.Attempt, Instance: d.Inst, VideoSize: d.VideoSize})
		if err != nil {
			return errtext.Errorf("a try does not encode: %w", err)
		}
		state := stateRefused
		if d.Delivered {
			state = stateDelivered
		}
		id, _, err := sqlitestore.One(ctx, tx, scanInt, `insert into history (at, kind, site, candidate, release, target, variant, state, refusal, by_hand, path, facts)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, coalesce((select path from videos where id = ?), ''), ?) returning id`,
			d.At.UnixMilli(), int(kindOf(d.Items)), d.Provenance.Provider, d.Candidate[:], d.Provenance.Release, d.Target.String(), int(d.Variant), state, d.Refusal, d.Provenance.Manual, d.Inst, string(facts))
		if err != nil {
			return err
		}
		for _, k := range d.Items {
			p := placeOf(k)
			if err := exec(ctx, tx, "insert into history_episodes (name, season, episode, try) values (?, ?, ?, ?) on conflict do nothing", p.name, p.season, p.episode, id); err != nil {
				return err
			}
			if _, err := tx.Changed(ctx, changedHistory, p.name); err != nil {
				return err
			}
		}
	}
	return nil
}

// RootHistory is every try for an episode of r.
func RootHistory(r media.RootKey) HistoryFilter {
	return HistoryFilter{at: place{name: r.String()}, all: true}
}

// ItemHistory is every try for k.
func ItemHistory(k media.Key) HistoryFilter { return HistoryFilter{at: placeOf(k)} }

// TryResult is how a try ended.
type TryResult uint8

// The results: the subtitle was saved, or was not taken.
const (
	TryDelivered TryResult = iota + 1
	TryRefused
)

var tryResultNames = []string{TryDelivered: "delivered", TryRefused: "refused"}

// MarshalText is delivered or refused.
func (r TryResult) MarshalText() ([]byte, error) {
	return enumtext.Marshal(tryResultNames, "result", r)
}

// UnmarshalText reads MarshalText's words and refuses every other text.
func (r *TryResult) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(tryResultNames, "result", b, r)
}

// Values lists the words MarshalText writes.
func (TryResult) Values() []string { return enumtext.Values(tryResultNames) }

// HistoryFilter chooses tries, of those RootHistory or ItemHistory begins with or
// of all; its zero value chooses all.
type HistoryFilter struct {
	at     place
	Find   []string // each is a part of one of the title's names or of the release's, as textfold writes them
	Site   string
	Target language.Tag
	Kind   media.Kind
	Season *int
	Result TryResult
	all    bool // of the title at names, whatever the episode
}

// triedIn is inSeason for a try, which knows no season but that of its key.
const triedIn = `(e.season = ? or e.season >= ? and exists (select 1 from entries x join titles t on t.id = x.title
	where t.name = e.name and x.season = e.season and x.episode = e.episode and x.own_season = ?))`

func (f *HistoryFilter) list() *list {
	l := &list{from: "history h where h.state <> ?", args: []any{stateLockEnded}, order: []string{"h.id"}, desc: true}
	and := func(condition string, args ...any) {
		l.from += " and " + condition
		l.args = append(l.args, args...)
	}
	switch at := f.at; {
	case f.all:
		and("h.id in (select try from history_episodes where name = ?)", at.name)
	case at.name != "":
		and("h.id in (select try from history_episodes where name = ? and season = ? and episode = ?)", at.name, at.season, at.episode)
	}
	for _, piece := range f.Find {
		and(`(instr(lower(h.release), ?) > 0 or h.id in
			(select e.try from history_episodes e where e.name in (select t.name from titles t where instr(t.search, ?) > 0)))`, piece, piece)
	}
	if f.Site != "" {
		and("h.site = ?", f.Site)
	}
	if f.Target != (language.Tag{}) {
		and("h.target = ?", f.Target.String())
	}
	if f.Kind != 0 {
		and("h.kind = ?", int(f.Kind))
	}
	switch {
	case f.Season == nil:
	case f.at.name != "":
		and("h.id in (select e.try from history_episodes e where e.name = ? and "+triedIn+")", append([]any{f.at.name}, seasonArgs(*f.Season)...)...)
	default:
		and("h.id in (select e.try from history_episodes e where "+triedIn+")", seasonArgs(*f.Season)...)
	}
	if state := map[TryResult]int{TryDelivered: stateDelivered, TryRefused: stateRefused}[f.Result]; state != 0 {
		and("h.state = ?", state)
	}
	return l
}

// History answers up to limit of the tries f chooses, newest first.
func (s *Store) History(ctx context.Context, f HistoryFilter, from From, limit int) (Page[Download], error) {
	return pageOf(ctx, s, f.list(), from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]Download, error) {
		return eachPlace(places, func(id [1]int64) (Download, error) { return readTry(ctx, tx, id[0]) })
	})
}

func readTry(ctx context.Context, tx *sqlitestore.Tx, id int64) (Download, error) {
	d, _, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (Download, error) {
		var d Download
		var when int64
		var target, facts string
		var candidate []byte
		var state int
		if err := rs.Scan(&when, &candidate, &target, &d.Variant, &state, &d.Refusal, &facts); err != nil {
			return d, err
		}
		var f tryFacts
		if err := json.Unmarshal([]byte(facts), &f); err != nil {
			return d, corrupt("a try", err)
		}
		copy(d.Candidate[:], candidate)
		d.At, d.Target, d.Delivered = instant(when), tagOf(target), state == stateDelivered
		d.Provenance, d.Run, d.Attempt, d.Inst, d.VideoSize = f.Origin.provenance(), f.Run, f.Attempt, f.Instance, f.VideoSize
		return d, nil
	}, "select at, candidate, target, variant, state, refusal, facts from history where id = ?", id)
	if err != nil {
		return d, err
	}
	if there, e := exists(ctx, tx, "select 1 from videos where id = ?", d.Inst); e != nil || !there {
		d.Inst, err = 0, e
	}
	if err != nil {
		return d, err
	}
	d.Items, err = keysAt(ctx, tx, "select name, season, episode from history_episodes where try = ? order by name, season, episode", id)
	return d, err
}

// keysAt are the episodes query names.
func keysAt(ctx context.Context, tx *sqlitestore.Tx, query string, args ...any) (out []media.Key, err error) {
	err = sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
		var p place
		if e := rs.Scan(&p.name, &p.season, &p.episode); e != nil {
			return e
		}
		if k, ok := keyOf(p); ok {
			out = append(out, k)
		}
		return nil
	}, query, args...)
	return out, err
}
