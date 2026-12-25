package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/bolttabletest"
)

const video, ours = "/tv/a/a.mkv", "/tv/a/a.fr.srt"

// saving is a plan to save a French subtitle for 1x01 of series 5.
func saving() *Plan {
	of := []Of{at(SeriesID(5), 1, 1, 11)}
	when := time.Unix(1000, 0).UTC()
	return &Plan{
		At: when, Path: ours, SHA256: "new", Job: Save, Video: video, For: of, Text: []byte("text"),
		After:  &Subtitle{Path: ours, Video: video, Speech: french, SHA256: "new", Saved: when},
		Tell:   []Event{{At: time.Now(), What: "saved", Of: of}},
		Failed: []Event{{At: time.Now(), What: "not_saved", Of: of}},
	}
}

func withEpisode(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func lines(t *testing.T, s *Store, id ID) []string {
	t.Helper()
	list, err := s.History(t.Context(), id, 99)
	must(t, err)
	var out []string
	for _, e := range list {
		out = append(out, e.What)
	}
	return out
}

func paths(t *testing.T, s *Store, video string) []string {
	t.Helper()
	list, err := s.SubtitlesOf(t.Context(), video)
	must(t, err)
	var out []string
	for _, v := range list {
		out = append(out, v.Path)
	}
	return out
}

func TestASaveIsAllOrNothing(t *testing.T) {
	t.Run("done", func(t *testing.T) {
		s := withEpisode(t)
		must(t, s.Begin(t.Context(), &Plan{Path: "/tv/a/old.srt", SHA256: "o", Job: Save, Video: video, After: &Subtitle{Path: "/tv/a/old.srt", Video: video, SHA256: "o"}}))
		must(t, s.End(t.Context(), "/tv/a/old.srt", true))
		p := saving()
		p.Removes, p.LockBy = []Must{{Path: "/tv/a/old.srt", SHA256: "o"}}, "ann"
		must(t, s.Begin(t.Context(), p))
		if got := paths(t, s, video); !slices.Equal(got, []string{"/tv/a/old.srt"}) {
			t.Errorf("records before the end: %q", got)
		}
		must(t, s.End(t.Context(), ours, true))
		if got := paths(t, s, video); !slices.Equal(got, []string{ours}) {
			t.Errorf("records %q, want ours alone", got)
		}
		wantHeld(t, s, "ann@series-tvdb-5 1x01")
		if got := lines(t, s, SeriesID(5)); !slices.Equal(got, []string{"saved"}) {
			t.Errorf("history %q", got)
		}
		if err := s.End(t.Context(), ours, true); !errors.Is(err, ErrPlanGone) {
			t.Errorf("ended twice: %v", err)
		}
	})
	t.Run("not done", func(t *testing.T) {
		s := withEpisode(t)
		p := saving()
		p.LockBy = "ann"
		must(t, s.Begin(t.Context(), p))
		must(t, s.End(t.Context(), ours, false))
		wantHeld(t, s)
		if got := lines(t, s, SeriesID(5)); len(paths(t, s, video)) != 0 || !slices.Equal(got, []string{"not_saved"}) {
			t.Errorf("history %q, want the failure alone and no record", got)
		}
	})
}

// Case J12 and rule 27: a kill costs no download.
func TestAPlanSurvivesAKillWithItsText(t *testing.T) {
	st := bolttabletest.NewStore(t, schema, bolttable.Options{Name: "subflux"})
	s := &Store{db: st.DB}
	take(t, s, "sonarr", series("1", 5, "/tv/a", "1x01=11:a.mkv"))
	must(t, s.Begin(t.Context(), saving()))
	st.Crash(t)
	s = &Store{db: st.DB}
	list, err := s.Plans(t.Context())
	must(t, err)
	if len(list) != 1 || list[0].Path != ours || list[0].Text != nil {
		t.Fatalf("plans %+v", list)
	}
	p, err := s.PlanFor(t.Context(), ours)
	if err != nil || string(p.Text) != "text" {
		t.Errorf("text %q, %v", p.Text, err)
	}
	must(t, s.End(t.Context(), ours, true))
}

func TestWhatASaveRefuses(t *testing.T) {
	refused := func(t *testing.T, s *Store, p *Plan, want error) {
		t.Helper()
		before, _ := s.Plans(t.Context())
		if err := s.Begin(t.Context(), p); !errors.Is(err, want) {
			t.Errorf("%v, want %v", err, want)
		}
		if after, _ := s.Plans(t.Context()); len(after) != len(before) {
			t.Error("a refused plan was written")
		}
	}
	t.Run("a video nobody lists", func(t *testing.T) { refused(t, newStore(t), saving(), ErrUnknownVideo) })
	t.Run("a title without a number", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 0, "/tv/a", "1x01=11:a.mkv"))
		refused(t, s, saving(), ErrResting)
	})
	t.Run("an episode that left the video", func(t *testing.T) {
		s := newStore(t)
		take(t, s, "sonarr", series("1", 5, "/tv/a", "1x02=22:a.mkv", "1x01=11:b.mkv"))
		refused(t, s, saving(), ErrOtherEpisode)
	})
	t.Run("two sources that call it different episodes", func(t *testing.T) {
		s := withEpisode(t)
		take(t, s, "sonarr4", series("7", 5, "/tv/a", "1x02=22:a.mkv"))
		refused(t, s, saving(), ErrClash)
	})
	t.Run("another change of the same file", func(t *testing.T) {
		s := withEpisode(t)
		must(t, s.Begin(t.Context(), saving()))
		refused(t, s, saving(), ErrBusy)
		other := saving()
		other.Path, other.Removes = "/tv/a/other.srt", []Must{{Path: ours}}
		refused(t, s, other, ErrBusy)
	})
	t.Run("two sources that agree are one video", func(t *testing.T) {
		s := withEpisode(t)
		take(t, s, "sonarr4", series("7", 5, "/tv/a", "1x01=11:a.mkv"))
		must(t, s.Begin(t.Context(), saving()))
	})
}

// Rule 28: what was true when the plan was made is asked again.
func TestAnEpisodeCanLeaveWhileItIsSaved(t *testing.T) {
	s := withEpisode(t)
	p := saving()
	must(t, s.Begin(t.Context(), p))
	must(t, s.StillHeld(t.Context(), p))
	take(t, s, "sonarr", series("1", 5, "/tv/a", "1x03=11:a.mkv"))
	if err := s.StillHeld(t.Context(), p); !errors.Is(err, ErrOtherEpisode) {
		t.Errorf("%v, want ErrOtherEpisode", err)
	}
}

func saved(t *testing.T) *Store {
	t.Helper()
	s := withEpisode(t)
	must(t, s.Begin(t.Context(), saving()))
	must(t, s.End(t.Context(), ours, true))
	return s
}

func TestRetimeAndDelete(t *testing.T) {
	t.Run("a retime counts what was written", func(t *testing.T) {
		s := saved(t)
		after := &Subtitle{Path: ours, Video: video, Speech: french, SHA256: "later", Shift: Shift{Offset: time.Second}}
		must(t, s.Begin(t.Context(), &Plan{Path: ours, SHA256: "new", Job: Retime, Video: video, After: after}))
		must(t, s.End(t.Context(), ours, true))
		list, err := s.SubtitlesOf(t.Context(), video)
		if err != nil || len(list) != 1 || list[0].Written != 2 || list[0].Shift.Offset != time.Second {
			t.Errorf("%+v, %v", list, err)
		}
	})
	t.Run("a delete", func(t *testing.T) {
		s := saved(t)
		must(t, s.Begin(t.Context(), &Plan{Path: ours, SHA256: "new", Job: Delete, Video: video}))
		must(t, s.End(t.Context(), ours, true))
		if got := paths(t, s, video); len(got) != 0 {
			t.Errorf("records %q", got)
		}
	})
	t.Run("not of another content", func(t *testing.T) {
		s := saved(t)
		if err := s.Begin(t.Context(), &Plan{Path: ours, SHA256: "edited", Job: Delete, Video: video}); !errors.Is(err, ErrNotOurs) {
			t.Errorf("%v, want ErrNotOurs", err)
		}
	})
}

// Rules 4 and 29: a record follows its file or stays.
func TestARecordFollowsItsFile(t *testing.T) {
	s := saved(t)
	from := Must{Path: ours, SHA256: "new"}
	must(t, s.Follow(t.Context(), Followed{From: from}))
	list, err := s.SubtitlesOf(t.Context(), video)
	if err != nil || len(list) != 1 || !list[0].Lost {
		t.Fatalf("%+v, %v; want the record marked", list, err)
	}
	if err := s.Follow(t.Context(), Followed{From: Must{Path: ours, SHA256: "x"}, To: "/tv/b.srt", Video: "/tv/b.mkv"}); !errors.Is(err, ErrNotOurs) {
		t.Errorf("%v, want ErrNotOurs", err)
	}
	must(t, s.Follow(t.Context(), Followed{From: from, To: "/tv/a/b.fr.srt", Video: "/tv/a/b.mkv"}))
	list, err = s.SubtitlesOf(t.Context(), "/tv/a/b.mkv")
	if err != nil || len(list) != 1 || list[0].Lost || list[0].Lang != "fr" || len(paths(t, s, video)) != 0 {
		t.Errorf("%+v, %v", list, err)
	}
}

// Rule 19: a changed path mapping takes our records and the known titles along.
func TestAChangedMapping(t *testing.T) {
	s := saved(t)
	lock(t, s, "a", at(SeriesID(5), 1, 1, 11))
	must(t, s.Remap(t.Context(), "sonarr", "/tv", "/media/series/"))
	if got := paths(t, s, "/media/series/a/a.mkv"); !slices.Equal(got, []string{"/media/series/a/a.fr.srt"}) {
		t.Errorf("records %q", got)
	}
	take(t, s, "sonarr", series("1", 6, "/media/series/a", "1x01=11:a.mkv"))
	wantHeld(t, s, "a@series-tvdb-6 1x01")
}
