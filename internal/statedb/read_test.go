package statedb

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// read runs one read of src over scope that lists roots, each with one episode.
func (l library) read(scope Scope, end End, roots ...mediasource.Root) error {
	l.t.Helper()
	r := l.BeginRead("sonarr", scope)
	for i := range roots {
		if _, err := r.Report(l.t.Context(), &roots[i], []mediasource.Item{ep(string(roots[i].Native.ID), 1, "/tv/"+string(roots[i].Native.ID)+".mkv")}); err != nil {
			l.t.Fatal(err)
		}
	}
	return r.End(l.t.Context(), end)
}

func (l library) titles() []string { return l.texts("select native from titles order by native") }

func TestReadEnd(t *testing.T) {
	x, y, z := series("x", 1), series("y", 2), series("z", 3)
	for _, c := range []struct {
		name  string
		scope Scope
		end   End
		lists []mediasource.Root
		want  []string
	}{
		{"whole", Scope{}, End{Whole: true}, []mediasource.Root{x, y}, []string{"x", "y"}},
		{"broken off", Scope{}, End{}, []mediasource.Root{x}, []string{"x", "y", "z"}},
		{"one that could not be read", Scope{}, End{Whole: true, Unread: []mediasource.NativeRef{z.Native}}, []mediasource.Root{x}, []string{"x", "z"}},
		{"series broken off", Scope{}, End{Whole: true, Unfinished: []media.Kind{media.Episode}}, []mediasource.Root{x}, []string{"x", "y", "z"}},
		{"films alone", Scope{Kinds: []media.Kind{media.Movie}}, End{Whole: true}, nil, []string{"x", "y", "z"}},
		{"one title, gone", Scope{Titles: []mediasource.NativeRef{y.Native}}, End{Whole: true}, nil, []string{"x", "z"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newLibrary(t, "sonarr")
			if err := l.read(Scope{}, End{Whole: true}, x, y, z); err != nil {
				t.Fatal(err)
			}
			l.made("tvdb-2", 1, "/tv/y.mkv")
			if err := l.read(c.scope, c.end, c.lists...); err != nil {
				t.Fatal(err)
			}
			if got := l.titles(); !slices.Equal(got, c.want) {
				t.Errorf("titles %q, want %q", got, c.want)
			}
			if got := l.texts("select native from entries order by native"); !slices.Equal(got, c.want) {
				t.Errorf("entries of %q, want of %q", got, c.want)
			}
			l.want(moved("tvdb-2-1", "tvdb-2 1x1"))
		})
	}
}

// TestReadSeesWhatAnotherOneHeard: a title a read of changes brings while a whole
// one runs is not gone at the whole one's end.
func TestReadSeesWhatAnotherOneHeard(t *testing.T) {
	l := newLibrary(t, "sonarr")
	whole := l.BeginRead("sonarr", Scope{})
	n := series("new", 9)
	if err := l.read(Scope{Titles: []mediasource.NativeRef{n.Native}}, End{Whole: true}, n); err != nil {
		t.Fatal(err)
	}
	if err := whole.End(t.Context(), End{Whole: true}); err != nil {
		t.Fatal(err)
	}
	if got := l.titles(); !slices.Equal(got, []string{"new"}) {
		t.Errorf("titles %q, want the new one", got)
	}
}

// TestShrunkList: a source that suddenly lists little loses nothing until it is
// believed; one of a few titles is believed at once.
func TestShrunkList(t *testing.T) {
	t.Run("a few", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		if err := l.read(Scope{}, End{Whole: true}, series("x", 1), series("y", 2)); err != nil {
			t.Fatal(err)
		}
		l.made("tvdb-1", 1, "")
		if err := l.read(Scope{}, End{Whole: true}); err != nil || len(l.titles()) > 0 {
			t.Errorf("%v and %d titles, want none", err, len(l.titles()))
		}
		l.want(moved("tvdb-1-1", "tvdb-1 1x1"))
	})
	l := newLibrary(t, "sonarr")
	var all []mediasource.Root
	for i := range 30 {
		all = append(all, series(fmt.Sprintf("s%02d", i), uint64(100+i)))
	}
	if err := l.read(Scope{}, End{Whole: true}, all...); err != nil {
		t.Fatal(err)
	}
	err := l.read(Scope{}, End{Whole: true}, all[:3]...)
	if e := (*ShrunkError)(nil); !errors.As(err, &e) || *e != (ShrunkError{Before: 30, Gone: 27}) || len(l.titles()) != 30 {
		t.Errorf("%v and %d titles, want a ShrunkError and all 30", err, len(l.titles()))
	}
	if err := l.read(Scope{}, End{Whole: true, Shrunk: true}, all[:3]...); err != nil || len(l.titles()) != 3 {
		t.Errorf("agreed to: %v and %d titles, want 3", err, len(l.titles()))
	}
}
