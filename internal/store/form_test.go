package store

import (
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/go/outbound/site"
)

var writeForm = flag.Bool("write-form", false, "write testdata/form1.db.gz anew; only before the first release")

// oneOfEach has a record in every table that an update must keep.
type oneOfEach struct {
	locks     []Lock
	waits     []Wait
	events    []Event
	subtitles []Subtitle
	news      []News
	tries     []Try
	pace      site.State
	home      ID
}

func theRecords() oneOfEach {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	film := Of{Title: MovieID(603)}
	episode := Of{Title: SeriesID(81189), Season: 1, Number: 2, TVDB: 349232}
	return oneOfEach{
		locks:  []Lock{{At: at, Of: film, Lang: "fr", By: "person:1"}, {At: at, Of: episode, Lang: "pt-BR", Kind: "sdh"}},
		waits:  []Wait{{Asked: at.AddDate(80, 0, 0), Of: film, Lang: "fr", Site: "one", Empty: 2}},
		events: []Event{{At: at, Lang: "fr", What: "saved", Path: "/films/a.fr.srt", Site: "one", Release: "A-GRP", Of: []Of{film}, ByHand: true}},
		subtitles: []Subtitle{{
			Saved: at, Modified: at, Version: Version{Modified: at, Size: 7}, Lang: "fr", Path: "/films/a.fr.srt", Video: "/films/a.mkv", Site: "one", Release: "A-GRP",
			SHA256: "x", Original: []byte("o"), Shift: Shift{Offset: time.Second, Rate: 1.04}, Size: 3, ByHand: true, Doubtful: true, Written: 1,
		}},
		news:  []News{{Since: at, Who: "plex", Video: "/films/a.mkv"}},
		tries: []Try{{At: at.AddDate(80, 0, 0), Video: "/films/a.mkv", Site: "one", Key: "k", Why: "saved", Version: Version{Size: 7}, Text: []byte("t")}},
		pace:  site.State{KeyID: "1", Stopped: true, Refusals: 3},
		home:  MovieID(603),
	}
}

// TestTheFirstForm opens a file of the first form. A change of what is kept needs
// the next form and a step from this one, or it fails here.
func TestTheFirstForm(t *testing.T) {
	const file = "testdata/form1.db.gz"
	want := theRecords()
	path := filepath.Join(t.TempDir(), "subflux.db")
	if !*writeForm {
		unpack(t, file, path)
	}
	s, err := Open(t.Context(), path, bolttable.Options{})
	must(t, err)
	defer s.Close(t.Context())
	if *writeForm {
		t.Cleanup(func() { pack(t, path, file) })
		title := Title{Inner: "1", ID: want.home, Folder: "/films", Name: "A", Files: map[string]File{"1": {Path: "/films/a.mkv", Size: 7}}, Episodes: []Listed{{File: "1"}}}
		_, err = s.Take(t.Context(), Reading{Source: "films", Titles: []Title{title}, Whole: true})
		must(t, err)
		must(t, s.db.Update(t.Context(), func(tx *bolttable.Tx) error { return want.save(tx) }))
		must(t, s.SetPace(t.Context(), "one", &want.pace))
	}
	got := oneOfEach{}
	got.locks, err = s.Locks(t.Context())
	must(t, err)
	got.waits, err = s.Waits(t.Context())
	must(t, err)
	got.events, err = s.History(t.Context(), want.home, 9)
	must(t, err)
	got.subtitles, err = s.SubtitlesIn(t.Context(), filepath.Dir("/films/a.mkv"))
	must(t, err)
	got.news, err = s.News(t.Context())
	must(t, err)
	got.tries, err = s.TriesOf(t.Context(), "/films/a.mkv", Version{Size: 7})
	must(t, err)
	got.pace, err = s.Pace(t.Context(), "one")
	must(t, err)
	must(t, s.db.View(t.Context(), func(r *bolttable.ReadTx) error {
		h, _, err := homes.Get(r, Home{Source: "films", Folder: "/films"}.key())
		got.home = h.ID
		return err
	}))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
}

func (o *oneOfEach) save(tx *bolttable.Tx) error {
	for i := range o.events {
		if err := tell(tx, &o.events[i]); err != nil {
			return err
		}
	}
	for _, err := range []error{
		putAll(tx, locks, o.locks, (*Lock).key), putAll(tx, waits, o.waits, (*Wait).key), putAll(tx, news, o.news, (*News).key), putAll(tx, tries, o.tries, (*Try).key),
		putAll(tx, subtitles, o.subtitles, func(s *Subtitle) string { return s.Path }),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}

func unpack(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	must(t, err)
	defer in.Close()
	z, err := gzip.NewReader(in)
	must(t, err)
	b, err := io.ReadAll(z)
	must(t, err)
	must(t, os.WriteFile(to, b, 0o600))
}

func pack(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	must(t, err)
	var out bytes.Buffer
	z, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	must(t, err)
	_, err = z.Write(b)
	must(t, errors.Join(err, z.Close(), os.WriteFile(to, out.Bytes(), 0o600)))
}
