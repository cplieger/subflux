package main

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/go/process/problem"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/store"
)

// player is a media server that answers as it is told to.
type player struct {
	says  func(video string) error
	heard []string
}

func (*player) Check(context.Context) error { return nil }

func (p *player) Tell(_ context.Context, video string) error {
	p.heard = append(p.heard, video)
	return p.says(video)
}

func TestWhoIsToldWhat(t *testing.T) {
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "subflux.db"), bolttable.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	film := func(n string) store.Title {
		return store.Title{Inner: n, ID: store.MovieID(uint64(n[0])), Folder: "/films", Files: map[string]store.File{n: {Path: "/films/" + n + ".mkv", Size: 1}}, Episodes: []store.Listed{{File: n}}}
	}
	if _, err := st.Take(t.Context(), store.Reading{Source: "films", Whole: true, Titles: []store.Title{film("a"), film("b"), film("c"), film("d")}}); err != nil {
		t.Fatal(err)
	}
	var says error
	p := &player{says: func(string) error { return says }}
	a := &app{log: slog.New(slog.DiscardHandler), store: st, problems: problem.New(problem.Config{Kinds: problemKinds, Log: slog.New(slog.DiscardHandler)})}
	use := func() {
		a.servers = map[string]*audience{"plex": {server: p, paths: []pathSetting{{There: "/data", Here: "/films"}}, fresh: time.Now()}, "broken": {}}
	}
	use()
	save := func(video string) {
		t.Helper()
		plan := &store.Plan{Job: store.Save, Path: video + ".fr.srt", SHA256: "x", Video: video, At: time.Now(), For: []store.Of{{Title: store.MovieID(uint64(filepath.Base(video)[0]))}}, Inform: []string{"plex", "broken", "removed"}, After: &store.Subtitle{Path: video + ".fr.srt", Video: video, Lang: "fr", SHA256: "x"}}
		if err := st.Begin(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
		if err := st.End(t.Context(), plan, true); err != nil {
			t.Fatal(err)
		}
	}
	tell := func(answer error, heard []string, waiting int, problems ...string) {
		t.Helper()
		says, p.heard = answer, nil
		if err := a.tell(t.Context()); err != nil {
			t.Fatal(err)
		}
		news, err := st.News(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		left := 0
		for i := range news {
			if news[i].Who == "plex" {
				left++
			}
		}
		var open []string
		for _, o := range a.problems.Open() {
			open = append(open, o.Code)
		}
		if !slices.Equal(p.heard, heard) || left != waiting || !slices.Equal(open, problems) {
			t.Errorf("after %v: heard %q, %d wait, problems %q; want %q, %d, %q", answer, p.heard, left, open, heard, waiting, problems)
		}
	}
	away := errors.New("no answer")
	save("/films/a.mkv")
	save("/films/b.mkv")
	tell(away, []string{"/data/a.mkv"}, 2, serverAway) // one try is enough to see it
	tell(nil, nil, 2, serverAway)                      // and it is left alone for a while
	use()                                              // the settings are saved again
	tell(nil, []string{"/data/a.mkv", "/data/b.mkv"}, 0)
	save("/films/c.mkv")
	tell(mediaserver.ErrFolder, []string{"/data/c.mkv"}, 1, serverFolder)
	save("/films/d.mkv")
	tell(nil, []string{"/data/d.mkv"}, 1, serverFolder) // which says nothing of the other folder
	use()
	tell(nil, []string{"/data/c.mkv"}, 0, serverFolder)
	news, err := st.News(t.Context())
	if err != nil || slices.ContainsFunc(news, func(n store.News) bool { return n.Who == "removed" }) || len(news) != 4 {
		t.Errorf("%+v, %v; want only what waits for the broken one", news, err)
	}
}
