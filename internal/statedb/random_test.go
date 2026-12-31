package statedb

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// episode is one real episode of the made-up source below. What is made for it
// is named after it, so that a mark at another one shows.
type episode struct {
	native, path string
	number       int
	marked       bool
	waits        bool // a site had nothing for it
	// lost says that the source knows no place for it now; number is its last one.
	lost bool
}

type show struct {
	native   string
	tvdb     uint64
	episodes []*episode
	away     bool
}

// world is what a source really holds, and changes one thing at a time.
type world struct {
	library
	r     *rand.Rand
	shows []*show
	// videos are the rows of the files by episode, which a rename leaves.
	videos map[string]string
	fresh  int
}

func (w *world) next() int { w.fresh++; return w.fresh }

func (s *show) free() int {
	n := 1
	for slices.ContainsFunc(s.episodes, func(e *episode) bool { return e.number == n }) {
		n++
	}
	return n
}

func (w *world) add(s *show) {
	id := w.next()
	s.episodes = append(s.episodes, &episode{native: fmt.Sprint("e", id), path: fmt.Sprintf("/tv/%s/%d.mkv", s.native, id), number: s.free()})
}

func (w *world) reorder(s *show) {
	placed := slices.DeleteFunc(slices.Clone(s.episodes), func(e *episode) bool { return e.lost })
	w.r.Shuffle(len(placed), func(i, j int) {
		placed[i].number, placed[j].number = placed[j].number, placed[i].number
	})
}

func rootOf(s *show) (mediasource.Root, []mediasource.Item) {
	items := make([]mediasource.Item, 0, len(s.episodes))
	for _, e := range s.episodes {
		it := ep(e.native, e.number, e.path)
		if e.lost {
			it.Numbering, it.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		}
		items = append(items, it)
	}
	return series(s.native, s.tvdb), items
}

func (w *world) tell(s *show) {
	root, items := rootOf(s)
	w.report("sonarr", root, items...)
}

func (w *world) whole() {
	w.t.Helper()
	r := w.BeginRead("sonarr", Scope{})
	for _, s := range w.shows {
		if s.away {
			continue
		}
		root, items := rootOf(s)
		if _, err := r.Report(w.t.Context(), &root, items); err != nil {
			w.t.Fatal(err)
		}
	}
	if err := r.End(w.t.Context(), End{Whole: true}); err != nil {
		w.t.Fatal(err)
	}
}

// step changes one thing and says what.
func (w *world) step() string {
	s := w.shows[w.r.IntN(len(w.shows))]
	if s.away {
		s.away = false
		w.whole()
		return s.native + " is back"
	}
	e := s.episodes[w.r.IntN(len(s.episodes))]
	switch w.r.IntN(12) {
	case 0:
		s.tvdb = uint64(w.next())
		w.tell(s)
		return s.native + " has another number"
	case 1:
		w.reorder(s)
		w.tell(s)
		return s.native + " is in another order"
	case 2:
		e.path = fmt.Sprintf("/tv/%s/%d.mkv", s.native, w.next())
		w.reorder(s)
		w.tell(s)
		return e.native + " has another file name, and its show another order"
	case 3:
		w.add(s)
		w.tell(s)
		return s.native + " has one more"
	case 4:
		if e.marked || len(s.episodes) == 1 {
			break
		}
		s.episodes = slices.DeleteFunc(s.episodes, func(o *episode) bool { return o == e })
		w.tell(s)
		return e.native + " is gone"
	case 5:
		if e.marked {
			break
		}
		e.marked, e.waits = true, true
		name := fmt.Sprint("tvdb-", s.tvdb)
		w.exec("insert into locks values(?, 1, ?, ?, 0, 0, '')", name, e.number, e.native)
		w.exec("insert into waits values(?, 1, ?, ?, 'en', 1, 0)", name, e.number, e.native)
		return e.native + " is marked"
	case 6:
		// Nobody remembers the last place of an episode whose title went.
		if slices.ContainsFunc(s.episodes, func(o *episode) bool { return o.lost }) {
			break
		}
		s.away = true
		w.whole()
		return s.native + " is away"
	case 7:
		_, before, err := w.Embedded(w.t.Context(), w.video(e.path))
		w.must(err)
		e.waits = e.waits && (before || e.lost) // another video ends them where the episode has its place
		w.must(w.PutEmbedded(w.t.Context(), w.video(e.path), VideoProbe{Stamp: stamp, Tracks: [][]EmbeddedTrack{nil, english}[w.r.IntN(2)]}))
		w.must(w.PutExternal(w.t.Context(), w.video(e.path), [][]LocalFile{nil, {{Name: "x.fr.srt", Tag: tag("fr")}}}[w.r.IntN(2)]))
		return e.native + " is looked into"
	case 8:
		o := s.episodes[w.r.IntN(len(s.episodes))]
		e.path, o.path = o.path, e.path
		w.tell(s)
		return e.native + " and " + o.native + " trade their file names"
	case 9:
		w.recount(policyOf(w.t, [][]string{{"en"}, {"fr"}, {"en", "fr"}}[w.r.IntN(3)]...))
		return "other languages are wanted"
	case 10:
		e.lost = true
		w.tell(s)
		return e.native + " has no place"
	case 11:
		if e.lost {
			e.lost, e.number = false, s.free()
			w.tell(s)
			return e.native + " has a place again"
		}
	}
	return "nothing"
}

// check compares the store with the world, and its counts with new ones.
func (w *world) check() {
	w.t.Helper()
	want, marks := map[string]string{}, 0
	for _, s := range w.shows {
		for _, e := range s.episodes {
			place := fmt.Sprintf("tvdb-%d 1x%d", s.tvdb, e.number)
			if !s.away {
				want["entry "+e.native] = place + " " + e.path
				if e.lost {
					want["entry "+e.native] = fmt.Sprintf("tvdb-%d -1x-1 %s", s.tvdb, e.path)
				}
			}
			if e.marked {
				want["lock "+e.native] = place
				if e.waits {
					want["wait "+e.native] = place
				}
				marks++
			}
		}
	}
	if got := w.where(); !maps.Equal(got, want) {
		w.t.Errorf("the store has\n%v\nwant\n%v", got, want)
	}
	videos := map[string]string{}
	for _, s := range w.texts("select native || ' ' || video from entries") {
		native, id, _ := strings.Cut(s, " ")
		if was := cmp.Or(w.videos[native], id); was != id {
			w.t.Errorf("the file of %s has row %s, want %s as before", native, id, was)
		}
		videos[native] = id
	}
	w.videos = videos
	if n := len(w.locks()); n != marks {
		w.t.Errorf("%d locks, want %d", n, marks)
	}
	if wrong, err := w.recheck(w.t.Context()); wrong > 0 || err != nil {
		w.t.Errorf("%d counts were wrong, %v", wrong, err)
	}
}

// TestWorld: whatever a source changes, the store holds what the source does, the
// gaps are counted right, and what was made for an episode is at that episode.
func TestWorld(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			w := &world{library: newLibrary(t, "sonarr"), r: rand.New(rand.NewPCG(seed, 1))}
			w.there = func(_ context.Context, path string) bool {
				return slices.ContainsFunc(w.shows, func(s *show) bool {
					return slices.ContainsFunc(s.episodes, func(e *episode) bool { return e.path == path })
				})
			}
			w.recount(policyOf(t, "en"))
			for i := range 4 {
				s := &show{native: fmt.Sprint("s", i), tvdb: uint64(w.next())}
				for range 3 {
					w.add(s)
				}
				w.shows = append(w.shows, s)
			}
			w.whole()
			w.check()
			var did []string
			for range 60 {
				did = append(did, w.step())
				if w.check(); t.Failed() {
					t.Fatalf("after %q", did[max(0, len(did)-6):])
				}
			}
		})
	}
}
