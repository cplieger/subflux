package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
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

// Download is one try of a run for a video's episodes, delivered or not, or a saved
// subtitle whose time was corrected. Refusal is stored as given; Candidate tells one
// candidate from another with the same release name.
type Download struct {
	At      time.Time
	Target  language.Tag
	Refusal string
	// Title is that of the series or film now, or the last it had once no source
	// lists it. The store fills it in, and ID, Year, Replaced, ReplacedID and Retimed.
	Title      string
	Items      []media.Key
	Provenance Provenance
	// Replaced is what a delivery took the place of, and for a corrected time what the
	// subtitle was before; nil for nothing.
	Replaced *Provenance
	// ReplacedID is the try that had brought what it took the place of, 0 for none.
	ReplacedID int64
	// Again is what search needs to have the subtitle sent once more, kept for a delivery
	// alone and never shown.
	Again []byte
	ID    int64
	Year  int
	// Account is that of the person who picked it or set its time, 0 for none.
	Account int64
	// Round is the one that had its video searched, 0 for none.
	Round     int64
	Attempt   int
	Inst      InstanceID
	Run       RunID
	Candidate [32]byte
	// VideoSize is the size of the video it was tried for, 0 when that is not known.
	VideoSize int64
	Variant   language.Variant
	Delivered bool
	Retimed   bool
}

func (d *Download) state() int {
	switch {
	case d.Retimed:
		return stateRetimed
	case d.Delivered && d.Replaced != nil:
		return stateReplaced
	case d.Delivered:
		return stateDelivered
	}
	return stateRefused
}

// tryFacts is what no query asks of a try, as JSON. The numbers are those of
// rank and timing.
type tryFacts struct {
	Form     int
	Origin   origin
	Replaced *origin `json:",omitempty"`
	// ReplacedID and Again are Download's.
	ReplacedID int64           `json:",omitempty"`
	Again      json.RawMessage `json:",omitempty"`
	Title      string          `json:",omitempty"`
	Year       int             `json:",omitempty"`
	Account    int64           `json:",omitempty"`
	Run        RunID
	Attempt    int
	Instance   InstanceID `json:",omitzero"`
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
		facts, err := factsOf(ctx, tx, d)
		if err != nil {
			return err
		}
		id, _, err := sqlitestore.One(ctx, tx, scanInt, `insert into history (at, kind, site, candidate, release, target, variant, state, refusal, by_hand, path, round, facts)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, coalesce((select path from videos where id = ?), ''), nullif(?, 0), ?) returning id`,
			d.At.UnixMilli(), int(kindOf(d.Items)), d.Provenance.Provider, d.Candidate[:], d.Provenance.Release, d.Target.String(), int(d.Variant), d.state(), d.Refusal, d.Provenance.Manual, d.Inst, d.Round, string(facts))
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

// factsOf is what no query asks of d, with the title it has now.
func factsOf(ctx context.Context, tx *sqlitestore.Tx, d *Download) ([]byte, error) {
	f := tryFacts{Form: form, Origin: originOf(&d.Provenance), Account: d.Account, Run: d.Run, Attempt: d.Attempt, Instance: d.Inst, VideoSize: d.VideoSize}
	if d.Replaced != nil {
		f.Replaced, f.ReplacedID = new(originOf(d.Replaced)), d.ReplacedID
	}
	if d.Delivered {
		f.Again = d.Again
	}
	if len(d.Items) > 0 {
		var err error
		if f.Title, f.Year, _, err = titleOf(ctx, tx, placeOf(d.Items[0]).name); err != nil {
			return nil, err
		}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, errtext.Errorf("a try does not encode: %w", err)
	}
	return b, nil
}

// titleOf is the title that goes by name, or did last, and its year.
func titleOf(ctx context.Context, tx *sqlitestore.Tx, name string) (title string, year int, found bool, err error) {
	_, found, err = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) { return struct{}{}, rs.Scan(&title, &year) },
		"select title, year from titles where name_last = ? order by name is null, id limit 1", name)
	return title, year, found, err
}

// RootHistory is every try for an episode of r.
func RootHistory(r media.RootKey) HistoryFilter {
	return HistoryFilter{at: place{name: r.String()}, all: true}
}

// ItemHistory is every try for k.
func ItemHistory(k media.Key) HistoryFilter { return HistoryFilter{at: placeOf(k)} }

// TryResult is how a try ended.
type TryResult uint8

// The results: the subtitle was saved, or was not taken; it was saved where there was
// none, or in place of another; the time of a saved one was corrected.
const (
	TryDelivered TryResult = iota + 1
	TryRefused
	tryAdded
	tryReplaced
	TryRetimed
)

var (
	tryResultNames = []string{TryDelivered: "delivered", TryRefused: "refused", tryAdded: "added", tryReplaced: "replaced", TryRetimed: "retimed"}
	resultStates   = [...][]any{TryDelivered: {stateDelivered, stateReplaced}, TryRefused: {stateRefused}, tryAdded: {stateDelivered}, tryReplaced: {stateReplaced}, TryRetimed: {stateRetimed}}
)

// MarshalText is delivered, refused, added, replaced or retimed.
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
	// Results are those wanted, none for all.
	Results []TryResult
	Round   int64
	all     bool // of the title at names, whatever the episode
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
	if f.Round != 0 {
		and("h.round = ?", f.Round)
	}
	if len(f.Results) > 0 {
		var states []any
		for _, r := range f.Results {
			states = append(states, resultStates[r]...)
		}
		and("h.state in (?"+strings.Repeat(", ?", len(states)-1)+")", states...)
	}
	return l
}

// History answers up to limit of the tries f chooses, newest first.
func (s *Store) History(ctx context.Context, f HistoryFilter, from From, limit int) (Page[Download], error) {
	return pageOf(ctx, s, f.list(), from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]Download, error) {
		return eachPlace(places, func(id [1]int64) (Download, error) { return readTry(ctx, tx, id[0]) })
	})
}

// Try is the line id of the history, false when there is none.
func (s *Store) Try(ctx context.Context, id int64) (d Download, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		if found, rerr = exists(ctx, tx, "select 1 from history where id = ? and state <> ?", id, stateLockEnded); rerr == nil && found {
			d, rerr = readTry(ctx, tx, id)
		}
		return rerr
	})
	return d, found, err
}

func readTry(ctx context.Context, tx *sqlitestore.Tx, id int64) (Download, error) {
	d, _, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (Download, error) {
		var d Download
		var when int64
		var target, facts string
		var candidate []byte
		var state int
		if err := rs.Scan(&when, &candidate, &target, &d.Variant, &state, &d.Refusal, &d.Round, &facts); err != nil {
			return d, err
		}
		var f tryFacts
		if err := json.Unmarshal([]byte(facts), &f); err != nil {
			return d, corrupt("a try", err)
		}
		copy(d.Candidate[:], candidate)
		d.At, d.Target = instant(when), tagOf(target)
		d.Delivered, d.Retimed = state == stateDelivered || state == stateReplaced, state == stateRetimed
		d.Provenance, d.Run, d.Attempt, d.Inst, d.VideoSize = f.Origin.provenance(), f.Run, f.Attempt, f.Instance, f.VideoSize
		d.ID, d.Title, d.Year, d.Account, d.Again = id, f.Title, f.Year, f.Account, f.Again
		if f.Replaced != nil {
			d.Replaced, d.ReplacedID = new(f.Replaced.provenance()), f.ReplacedID
		}
		return d, nil
	}, "select at, candidate, target, variant, state, refusal, coalesce(round, 0), facts from history where id = ?", id)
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
	if err != nil || len(d.Items) == 0 {
		return d, err
	}
	title, year, listed, err := titleOf(ctx, tx, placeOf(d.Items[0]).name)
	if listed {
		d.Title, d.Year = title, year
	}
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
