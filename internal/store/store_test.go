package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/bolttabletest"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return &Store{db: bolttabletest.NewStore(t, schema, bolttable.Options{Name: "subflux"}).DB}
}

var french = Speech{Lang: "fr"}

// film is a film in a folder of its own with one file.
func film(inner string, tmdb uint64, folder string) Title {
	return Title{
		Inner: inner, ID: MovieID(tmdb), Folder: folder, Name: folder,
		Episodes: []Listed{{File: "f" + inner}},
		Files:    map[string]File{"f" + inner: {Path: folder + "/film.mkv", Size: 1}},
	}
}

// series is a series whose episodes are written "1x02=22:b.mkv": the place, the
// own number (0 for none) and the file (nothing for none).
func series(inner string, tvdb uint64, folder string, episodes ...string) Title {
	t := Title{Inner: inner, ID: SeriesID(tvdb), Folder: folder, Name: folder, Files: map[string]File{}}
	for _, text := range episodes {
		place, rest, _ := strings.Cut(text, "=")
		own, file, _ := strings.Cut(rest, ":")
		season, number, _ := strings.Cut(place, "x")
		e := Listed{File: file}
		e.Season, _ = strconv.Atoi(season)
		e.Number, _ = strconv.Atoi(number)
		e.TVDB, _ = strconv.ParseUint(own, 10, 64)
		if file != "" {
			t.Files[file] = File{Path: folder + "/" + file, Size: 1}
		}
		t.Episodes = append(t.Episodes, e)
	}
	return t
}

func take(t *testing.T, s *Store, source string, list ...Title) Taken {
	t.Helper()
	got, err := s.Take(t.Context(), Reading{Source: source, Titles: list, Whole: true})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func at(id ID, season, number int, own uint64) Of {
	o := Of{TVDB: own}
	o.Title, o.Season, o.Number = id, season, number
	return o
}

func lock(t *testing.T, s *Store, by string, of Of) {
	t.Helper()
	if err := s.SetLocks(t.Context(), Lock{Of: of, Speech: french, By: by}); err != nil {
		t.Fatal(err)
	}
}

// held lists the locks as "who@place", sorted.
func held(t *testing.T, s *Store) []string {
	t.Helper()
	list, err := s.Locks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range list {
		out = append(out, l.By+"@"+l.String())
	}
	slices.Sort(out)
	return out
}

func wantHeld(t *testing.T, s *Store, want ...string) {
	t.Helper()
	if got := held(t, s); !slices.Equal(got, want) {
		t.Errorf("locks %q, want %q", got, want)
	}
}

// Cases A of CASES.md: a title's public number changes.
func TestATitlesNumberChanges(t *testing.T) {
	t.Run("all that belongs to it goes along", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		if err := errors.Join(
			s.SetWaits(t.Context(), Wait{Asked: time.Now(), Of: at(MovieID(603), 0, 0, 0), Speech: french, Site: "one", Empty: 3}),
			tellOne(t, s, &Event{At: time.Now(), What: "saved", Of: []Of{at(MovieID(603), 0, 0, 0)}}),
		); err != nil {
			t.Fatal(err)
		}
		if got := take(t, s, "radarr", film("1", 604, "/m/a")); got.Moved != 3 {
			t.Errorf("%+v, want 3 moved", got)
		}
		wantHeld(t, s, "ann@movie-tmdb-604 0x00")
		waits, _ := s.Waits(t.Context())
		if len(waits) != 1 || waits[0].Title != MovieID(604) || waits[0].Empty != 3 {
			t.Errorf("waits %+v", waits)
		}
		old, _ := s.History(t.Context(), MovieID(603), 9)
		now, err := s.History(t.Context(), MovieID(604), 9)
		if err != nil || len(old) != 0 || len(now) != 1 {
			t.Errorf("history %v, before %v, %v", now, old, err)
		}
	})
	t.Run("a new inner number in the same folder is the same title", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		take(t, s, "radarr", film("9", 604, "/m/a"))
		wantHeld(t, s, "ann@movie-tmdb-604 0x00")
	})
	t.Run("the same inner number in another folder is another title", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		other := film("1", 700, "/m/other")
		other.Files["f1"] = File{Path: "/m/other/other.mkv", Size: 9}
		take(t, s, "radarr", other)
		wantHeld(t, s, "ann@movie-tmdb-603 0x00")
	})
	t.Run("first none, then another", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		take(t, s, "radarr", film("1", 0, "/m/a"))
		wantHeld(t, s, "ann@movie-tmdb-603 0x00")
		take(t, s, "radarr", film("1", 604, "/m/a"))
		wantHeld(t, s, "ann@movie-tmdb-604 0x00")
	})
	t.Run("another title still has the old number", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		take(t, s, "radarr4k", film("1", 603, "/4k/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		take(t, s, "radarr", film("1", 604, "/m/a"))
		wantHeld(t, s, "ann@movie-tmdb-603 0x00")
	})
	t.Run("two swap", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 1, "/m/a"), film("2", 2, "/m/b"))
		lock(t, s, "a", at(MovieID(1), 0, 0, 0))
		lock(t, s, "b", at(MovieID(2), 0, 0, 0))
		take(t, s, "radarr", film("1", 2, "/m/a"), film("2", 1, "/m/b"))
		wantHeld(t, s, "a@movie-tmdb-2 0x00", "b@movie-tmdb-1 0x00")
	})
	t.Run("a chain", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 1, "/m/a"), film("2", 2, "/m/b"))
		lock(t, s, "a", at(MovieID(1), 0, 0, 0))
		lock(t, s, "b", at(MovieID(2), 0, 0, 0))
		take(t, s, "radarr", film("1", 2, "/m/a"), film("2", 3, "/m/b"))
		wantHeld(t, s, "a@movie-tmdb-2 0x00", "b@movie-tmdb-3 0x00")
	})
	t.Run("a lock of the new number's own stays", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"), film("2", 604, "/m/b"))
		lock(t, s, "a", at(MovieID(603), 0, 0, 0))
		lock(t, s, "b", at(MovieID(604), 0, 0, 0))
		take(t, s, "radarr", film("1", 604, "/m/a"), film("2", 604, "/m/b"))
		wantHeld(t, s, "a@movie-tmdb-603 0x00", "b@movie-tmdb-604 0x00")
	})
}

// Cases F: an episode gets another place.
func TestAnEpisodeMoves(t *testing.T) {
	id := SeriesID(5)
	t.Run("two swap", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv", "1x02=22:b.mkv"))
		lock(t, s, "a", at(id, 1, 1, 11))
		lock(t, s, "b", at(id, 1, 2, 22))
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x02=11:a.mkv", "1x01=22:b.mkv"))
		wantHeld(t, s, "a@series-tvdb-5 1x02", "b@series-tvdb-5 1x01")
	})
	t.Run("a chain with one lock", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv", "1x02=22:b.mkv", "1x03=33:c.mkv"))
		lock(t, s, "a", at(id, 1, 1, 11))
		lock(t, s, "b", at(id, 1, 2, 22))
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=99:", "1x02=11:a.mkv", "1x03=22:b.mkv", "1x04=33:c.mkv"))
		wantHeld(t, s, "a@series-tvdb-5 1x02", "b@series-tvdb-5 1x03")
	})
	t.Run("one without a file moves by its own number", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:"))
		lock(t, s, "a", at(id, 1, 1, 11))
		take(t, s, "sonarr", series("1", 5, "/tv/a", "2x01=11:"))
		wantHeld(t, s, "a@series-tvdb-5 2x01")
	})
	t.Run("one without an own number moves by its file", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=0:a.mkv"))
		lock(t, s, "a", at(id, 1, 1, 0))
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x05=0:a.mkv"))
		wantHeld(t, s, "a@series-tvdb-5 1x05")
	})
	t.Run("together with the title", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
		lock(t, s, "a", at(id, 1, 1, 11))
		take(t, s, "sonarr", series("1", 6, "/tv/a", "1x02=11:a.mkv"))
		wantHeld(t, s, "a@series-tvdb-6 1x02")
	})
	t.Run("two sources that do not agree move nothing", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
		take(t, s, "sonarr4", series("1", 5, "/t4/a", "1x01=11:a.mkv"))
		lock(t, s, "a", at(id, 1, 1, 11))
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x02=11:a.mkv"))
		wantHeld(t, s, "a@series-tvdb-5 1x01")
		take(t, s, "sonarr4", series("1", 5, "/t4/a", "1x02=11:a.mkv"))
		wantHeld(t, s, "a@series-tvdb-5 1x02")
	})
	t.Run("a line about two episodes changes only one name", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv", "1x02=22:a.mkv"))
		if err := tellOne(t, s, &Event{At: time.Now(), What: "saved", Of: []Of{at(id, 1, 1, 11), at(id, 1, 2, 22)}}); err != nil {
			t.Fatal(err)
		}
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv", "1x03=22:a.mkv"))
		got, err := s.History(t.Context(), id, 9)
		if err != nil || len(got) != 1 || !slices.Equal(got[0].Of, []Of{at(id, 1, 1, 11), at(id, 1, 3, 22)}) {
			t.Errorf("history %+v, %v", got, err)
		}
	})
}

// An update may empty what can be read again. The next reading still knows
// which number is the corrected one.
func TestANumberChangesAfterTheTitlesWereEmptied(t *testing.T) {
	s := newStore(t)
	take(t, s, "radarr", film("1", 603, "/m/a"))
	take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
	lock(t, s, "film", at(MovieID(603), 0, 0, 0))
	lock(t, s, "episode", at(SeriesID(5), 1, 1, 11))
	if err := s.db.Update(t.Context(), func(tx *bolttable.Tx) error {
		_, err := titles.Delete(tx, "radarr/1")
		_, err2 := titles.Delete(tx, "sonarr/1")
		return errors.Join(err, err2)
	}); err != nil {
		t.Fatal(err)
	}
	take(t, s, "radarr", film("1", 604, "/m/a"))
	take(t, s, "sonarr", series("1", 5, "/tv/a", "2x07=11:a.mkv"))
	wantHeld(t, s, "episode@series-tvdb-5 2x07", "film@movie-tmdb-604 0x00")
}

// Cases G: titles that go, and sources that fail.
func TestWhatASourceNoLongerLists(t *testing.T) {
	s := newStore(t)
	take(t, s, "radarr", film("1", 1, "/m/a"), film("2", 2, "/m/b"))
	take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
	lock(t, s, "a", at(MovieID(1), 0, 0, 0))

	if _, err := s.Take(t.Context(), Reading{Source: "radarr", Titles: []Title{film("2", 2, "/m/b")}}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, s, "radarr"); got != 2 {
		t.Errorf("%d films after a reading in part, want 2", got)
	}
	if _, err := s.Take(t.Context(), Reading{Source: "radarr", Whole: true}); !errors.Is(err, ErrEmptied) || count(t, s, "radarr") != 2 {
		t.Errorf("an empty list: %v and %d films, want ErrEmptied and 2", err, count(t, s, "radarr"))
	}
	if got := take(t, s, "radarr", film("2", 2, "/m/b")); got.Gone != 1 || got.Written != 0 {
		t.Errorf("%+v, want one gone and nothing written", got)
	}
	if _, err := s.Take(t.Context(), Reading{Source: "radarr", Whole: true, Emptied: true}); err != nil || count(t, s, "radarr") != 0 || count(t, s, "sonarr") != 1 {
		t.Errorf("confirmed: %v, %d films, %d series", err, count(t, s, "radarr"), count(t, s, "sonarr"))
	}
	wantHeld(t, s, "a@movie-tmdb-1 0x00") // it wakes when the title comes back
}

func count(t *testing.T, s *Store, source string) int {
	t.Helper()
	list, err := s.Titles(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// The result is the same in whatever order things are told, and where nothing
// changed nothing is written.
func TestTheSameAgainWritesNothing(t *testing.T) {
	s := newStore(t)
	list := []Title{film("1", 1, "/m/a"), film("2", 2, "/m/b"), series("3", 5, "/tv/a", "1x01=11:a.mkv")}
	if got := take(t, s, "one", list...); got.Written != 3 {
		t.Errorf("%+v, want 3 written", got)
	}
	slices.Reverse(list)
	if got := take(t, s, "one", list...); got.Written+got.Gone+got.Moved != 0 {
		t.Errorf("%+v, want nothing", got)
	}
}

func TestAMarkIsStoredWithWhatItStandsFor(t *testing.T) {
	s := newStore(t)
	mark := Source{Whole: time.Unix(100, 0).UTC(), UpTo: time.Unix(90, 0).UTC()}
	if _, err := s.Take(t.Context(), Reading{Source: "one", Titles: []Title{film("1", 1, "/m/a")}, Whole: true, Mark: &mark}); err != nil {
		t.Fatal(err)
	}
	take(t, s, "one", film("1", 1, "/m/a"))
	if got, err := s.SourceOf(t.Context(), "one"); err != nil || got != mark {
		t.Errorf("%+v, %v; want %+v", got, err, mark)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Take(ctx, Reading{Source: "two", Titles: []Title{film("1", 1, "/m/a")}, Whole: true, Mark: &mark}); err == nil {
		t.Error("a reading that broke off was taken")
	}
	if got, err := s.SourceOf(t.Context(), "two"); err != nil || got != (Source{}) {
		t.Errorf("%+v, %v; want no mark", got, err)
	}
}

// What a reading must not mix up, found by an outside reader.
func TestWhatStaysApart(t *testing.T) {
	tell := func(t *testing.T, s *Store, what string, id ID) {
		t.Helper()
		must(t, tellOne(t, s, &Event{At: time.Now(), What: what, Of: []Of{at(id, 0, 0, 0)}}))
	}
	t.Run("another film that took the folder", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		other := film("2", 700, "/m/a")
		other.Files["f2"] = File{Path: "/m/a/other.mkv", Size: 9}
		take(t, s, "radarr", other)
		wantHeld(t, s, "ann@movie-tmdb-603 0x00")
	})
	t.Run("a number lost while the folder moved comes back changed", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		take(t, s, "radarr", film("1", 0, "/m/b"))
		take(t, s, "radarr", film("1", 604, "/m/b"))
		wantHeld(t, s, "ann@movie-tmdb-604 0x00")
	})
	t.Run("the history of a number that is taken", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"), film("2", 604, "/m/b"))
		tell(t, s, "first", MovieID(603))
		tell(t, s, "second", MovieID(604))
		take(t, s, "radarr", film("1", 604, "/m/a"), film("2", 604, "/m/b"))
		if a, b := lines(t, s, MovieID(603)), lines(t, s, MovieID(604)); !slices.Equal(a, []string{"first"}) || !slices.Equal(b, []string{"second"}) {
			t.Errorf("603: %q, 604: %q; want each its own", a, b)
		}
	})
	t.Run("a better file under the same number", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "radarr", film("1", 603, "/m/a"))
		take(t, s, "radarr4k", film("8", 603, "/4k/a"))
		lock(t, s, "ann", at(MovieID(603), 0, 0, 0))
		better := film("8", 603, "/4k/a")
		better.Files["f8"] = File{Path: "/4k/a/better.mkv", Size: 99}
		take(t, s, "radarr4k", better)
		take(t, s, "radarr", film("1", 604, "/m/a"))
		wantHeld(t, s, "ann@movie-tmdb-603 0x00") // the other source still has it
	})
	t.Run("two sources with a file each and no own numbers", func(t *testing.T) {
		for range 20 { // it must not depend on the order of a map
			s := newStore(t)
			take(t, s, "one", series("1", 5, "/a", "1x01=0:a.mkv"))
			take(t, s, "two", series("1", 5, "/b", "1x01=0:b.mkv"))
			lock(t, s, "ann", at(SeriesID(5), 1, 1, 0))
			take(t, s, "one", series("1", 5, "/a", "1x02=0:a.mkv"))
			wantHeld(t, s, "ann@series-tvdb-5 1x01")
		}
	})
}

func TestLocksOfAVideoAreSetTogether(t *testing.T) {
	s := newStore(t)
	a, b := Lock{Of: at(SeriesID(5), 1, 1, 11), Speech: french, By: "ann"}, Lock{Of: at(SeriesID(5), 1, 2, 22), Speech: french, By: "ann"}
	must(t, s.SetLocks(t.Context(), a, b))
	wantHeld(t, s, "ann@series-tvdb-5 1x01", "ann@series-tvdb-5 1x02")
	must(t, s.EndLocks(t.Context(), a, b))
	must(t, s.EndLocks(t.Context(), a))
	wantHeld(t, s)
}

func TestASourceThatIsTakenOut(t *testing.T) {
	s := newStore(t)
	take(t, s, "one", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
	take(t, s, "two", series("1", 6, "/tv/b", "1x01=12:b.mkv"))
	l := Lock{Lang: "fr"}
	l.Title, l.Season, l.Number = SeriesID(5), 1, 1
	must(t, s.SetLocks(t.Context(), l))
	must(t, s.KeepSources(t.Context(), "two"))
	if list, err := s.Titles(t.Context(), ""); err != nil || len(list) != 1 || list[0].Source != "two" {
		t.Errorf("%+v, %v", list, err)
	}
	if locks, err := s.Locks(t.Context()); err != nil || len(locks) != 1 {
		t.Errorf("the lock went too: %+v, %v", locks, err)
	}
}

func TestTheWholeHistory(t *testing.T) {
	s := newStore(t)
	for i := range 5 {
		must(t, tellOne(t, s, &Event{At: time.Now(), What: []string{"saved", "chosen"}[i%2], Release: string(rune('a' + i)), Of: []Of{at(MovieID(uint64(i+1)), 0, 0, 0)}}))
	}
	read := func(what string, before uint64, n int) (out string) {
		t.Helper()
		list, err := s.Lines(t.Context(), what, before, n)
		must(t, err)
		for _, l := range list {
			out += l.Release
		}
		return out
	}
	list, err := s.Lines(t.Context(), "", 0, 2)
	must(t, err)
	if got := []string{read("", 0, 9), read("chosen", 0, 9), read("", list[1].ID, 2)}; !slices.Equal(got, []string{"edcba", "db", "cb"}) {
		t.Errorf("%q", got)
	}
}

func TestWhichVideosAreNew(t *testing.T) {
	s := newStore(t)
	one := Title{Inner: "1", ID: SeriesID(5), Folder: "/tv/a", Files: map[string]File{"1": {Path: "/tv/a/1.mkv", Size: 1}, "2": {Path: "/tv/a/2.mkv", Size: 1}}, Episodes: []Listed{{Number: 1, Season: 1, File: "1"}, {Number: 2, Season: 1, File: "2"}}}
	if got := take(t, s, "sonarr", one); !slices.Equal(got.Videos, []string{"/tv/a/1.mkv", "/tv/a/2.mkv"}) {
		t.Errorf("at first %q", got.Videos)
	}
	one.Files = map[string]File{"1": {Path: "/tv/a/1.mkv", Size: 1}, "9": {Path: "/tv/a/2.mkv", Size: 2}, "3": {Path: "/tv/a/3.mkv", Size: 1}}
	one.Episodes = []Listed{{Number: 1, Season: 1, File: "1"}, {Number: 2, Season: 1, File: "9"}, {Number: 3, Season: 1, File: "3"}}
	if got := take(t, s, "sonarr", one); !slices.Equal(got.Videos, []string{"/tv/a/2.mkv", "/tv/a/3.mkv"}) || len(got.Folders) != 1 {
		t.Errorf("then %q in %q", got.Videos, got.Folders)
	}
}

func tellOne(t *testing.T, s *Store, e *Event) error {
	t.Helper()
	return s.db.Update(t.Context(), func(tx *bolttable.Tx) error { return tell(tx, e) })
}
