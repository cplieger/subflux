package store

import (
	"errors"
	"testing"
	"time"

	"github.com/cplieger/go/outbound/site"
)

// Rule 33: not looked into, or another version now, is not "no tracks".
func TestTracksAreOfOneVersion(t *testing.T) {
	s := newStore(t)
	v := Version{Size: 7, Modified: time.Unix(5, 0)}
	if _, known, err := s.TracksOf(t.Context(), video, v); known || err != nil {
		t.Errorf("never looked: known %t, %v", known, err)
	}
	must(t, s.SetTracks(t.Context(), video, &Tracks{Version: v}))
	if list, known, err := s.TracksOf(t.Context(), video, v); !known || len(list) != 0 || err != nil {
		t.Errorf("%v, known %t, %v; want none and known", list, known, err)
	}
	if _, known, err := s.TracksOf(t.Context(), video, Version{Size: 8, Modified: v.Modified}); known || err != nil {
		t.Errorf("another version: known %t, %v", known, err)
	}
}

func TestWhoHasToBeTold(t *testing.T) {
	s := withEpisode(t)
	p := saving()
	p.Inform = []string{"plex", "jellyfin"}
	must(t, s.Begin(t.Context(), p))
	must(t, s.End(t.Context(), ours, true))
	list, err := s.News(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	again := list[0]
	again.Since = again.Since.Add(time.Second)
	must(t, s.SetNews(t.Context(), &again)) // the video changed once more while Jellyfin was told
	must(t, s.Told(t.Context(), &list[0]))
	must(t, s.Told(t.Context(), &list[1]))
	if left, err := s.News(t.Context()); err != nil || len(left) != 1 || left[0].Who != again.Who {
		t.Errorf("%+v, %v; want the newer one left", left, err)
	}
}

func TestAPaceIsKept(t *testing.T) {
	s := newStore(t)
	want := site.State{KeyID: "2", Used: 4, Stopped: true}
	must(t, s.SetPace(t.Context(), "one", &want))
	if got, err := s.Pace(t.Context(), "one"); err != nil || got != want {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err := s.Pace(t.Context(), "two"); err != nil || got != (site.State{}) {
		t.Errorf("%+v, %v; want nothing known", got, err)
	}
}

func TestNoNewMappingWhileAChangeIsOpen(t *testing.T) {
	s := withEpisode(t)
	must(t, s.Begin(t.Context(), saving()))
	if err := s.Remap(t.Context(), "sonarr", "/tv", "/media"); !errors.Is(err, ErrBusy) {
		t.Errorf("%v, want ErrBusy", err)
	}
}
