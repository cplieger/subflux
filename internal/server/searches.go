package server

import (
	"cmp"
	"context"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) searches() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("searches.get", s.searching),
		httpwire.Bind("searches.pause", s.pause),
		httpwire.Bind("searches.resume", s.goOn),
		httpwire.Bind("rounds.list", s.rounds),
		httpwire.Bind("rounds.drop", s.dropRound),
	}
}

// nextShown is how many of the videos in line are named.
const nextShown = 3

// running are the searches that run, none before subflux works.
func (s *server) running() (all []search.Searching, ids []statedb.InstanceID) {
	if active, ok := s.Active(); ok {
		all = active.Search.Searching()
	}
	for i := range all {
		ids = append(ids, all[i].Inst)
	}
	return all, ids
}

func (s *server) searching(ctx context.Context, _ httpwire.Call[none, none, none, none]) (doc wirespec.SearchesDoc, err error) {
	all, ids := s.running()
	line, err := s.Store.Line(ctx, ids, nextShown)
	if err != nil {
		return doc, err
	}
	rounds, err := s.Store.Running(ctx)
	if err != nil {
		return doc, err
	}
	doc = wirespec.SearchesDoc{PausedSince: line.PausedSince, Now: []wirespec.SearchingDoc{}, Next: each(line.Next, waitingDoc), Rounds: each(rounds, roundDoc), Left: wirespec.Count(line.Left)}
	for i := range line.Now {
		w := &line.Now[i]
		for j := range all {
			if all[j].Inst == w.Inst {
				doc.Now = append(doc.Now, wirespec.SearchingDoc{Since: all[j].Since, WaitingDoc: waitingDoc(w), Sites: each(all[j].Sites, func(a *search.SiteAsked) wirespec.SiteAskedDoc {
					return wirespec.SiteAskedDoc{Site: string(a.ID), State: a.State}
				})})
			}
		}
	}
	return doc, nil
}

func waitingDoc(w *statedb.Waiting) wirespec.WaitingDoc {
	return wirespec.WaitingDoc{Title: w.Title, Year: wirespec.Count(w.Year), Item: w.Item, Instance: w.Inst, ByPerson: w.Cause == statedb.Item}
}

func roundDoc(r *statedb.Round) wirespec.RoundDoc {
	n := func(n int) wirespec.Count { return wirespec.Count(n) }
	return wirespec.RoundDoc{
		Began: r.Began, Last: r.Last, Source: r.Source, ID: wirespec.Serial(r.ID), Asked: n(r.Searched + r.Later + r.Dropped + r.Left),
		Searched: n(r.Searched), Later: n(r.Later), Dropped: n(r.Dropped), Left: n(r.Left), Found: n(r.Found), Refused: n(r.Refused), Unsaved: n(r.Unsaved), Runs: r.Runs,
	}
}

func (s *server) pause(ctx context.Context, _ httpwire.Call[none, none, none, none]) (none, error) {
	who := s.Caller(ctx).Owner
	if err := s.Store.Pause(ctx, who); err != nil {
		return none{}, err
	}
	s.log().Info("search.queue.paused", "account_id", who)
	s.Searched()
	return none{}, nil
}

func (s *server) goOn(ctx context.Context, _ httpwire.Call[none, none, none, none]) (none, error) {
	if err := s.Store.Resume(ctx); err != nil {
		return none{}, err
	}
	s.log().Info("search.queue.resumed", "account_id", s.Caller(ctx).Owner)
	s.Searched()
	return none{}, nil
}

func (s *server) rounds(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (httpwire.List[wirespec.RoundDoc], error) {
	return page(ctx, &c, s.Store.Rounds, roundDoc)
}

func (s *server) dropRound(ctx context.Context, c httpwire.Call[wirespec.RoundParams, none, none, none]) (none, error) {
	_, ids := s.running()
	if err := s.Store.DropRound(ctx, int64(c.Params.Round), ids); err != nil {
		return none{}, err
	}
	s.log().Info("search.round.dropped", "round_id", int64(c.Params.Round), "account_id", s.Caller(ctx).Owner)
	s.Searched()
	return none{}, nil
}

// daysShown is how many days are counted when a call names no number.
const daysShown = 30

func (s *server) historyDays(ctx context.Context, c httpwire.Call[none, wirespec.HistoryDaysQuery, none, none]) (doc wirespec.HistoryDaysDoc, err error) {
	f, some := triesOf(&c.Query.HistoryChoice)
	zone, n := s.Zone(ctx), cmp.Or(int(c.Query.Days), daysShown)
	y, m, d := time.Now().In(zone).Date()
	starts := make([]time.Time, n+1)
	for i := range starts {
		starts[i] = dayStart(y, m, d-n+1+i, zone)
	}
	days, sites := make([]statedb.Tally, n), []statedb.Tally(nil)
	for i := range days {
		days[i].Day = starts[i]
	}
	if some {
		if days, sites, err = s.Store.Tallies(ctx, f, starts); err != nil {
			return doc, err
		}
	}
	return wirespec.HistoryDaysDoc{
		Days: each(days, func(t *statedb.Tally) wirespec.DayTallyDoc {
			return wirespec.DayTallyDoc{Day: t.Day.Format(time.DateOnly), TallyDoc: tallyDoc(t)}
		}),
		Sites: each(sites, func(t *statedb.Tally) wirespec.SiteTallyDoc {
			return wirespec.SiteTallyDoc{Site: t.Site, TallyDoc: tallyDoc(t)}
		}),
	}, nil
}

// dayStart is the first moment of a day in zone, which is not midnight where the clock
// skips or repeats that.
func dayStart(y int, m time.Month, d int, zone *time.Location) time.Time {
	day := time.Date(y, m, d, 12, 0, 0, 0, zone).Day()
	at := time.Date(y, m, d, 0, 0, 0, 0, zone).Add(-2 * time.Hour)
	for at.Day() != day {
		at = at.Add(15 * time.Minute)
	}
	return at
}

func tallyDoc(t *statedb.Tally) wirespec.TallyDoc {
	return wirespec.TallyDoc{Added: wirespec.Count(t.Added), Replaced: wirespec.Count(t.Replaced), Refused: wirespec.Count(t.Refused), Retimed: wirespec.Count(t.Retimed)}
}
