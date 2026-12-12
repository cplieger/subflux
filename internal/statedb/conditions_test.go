package statedb

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestSourceConditions(t *testing.T) {
	s, _ := newLibrary(t, "src", "other")
	reconcile(t, s, "src", prints(1, 1))
	a, b, lone, kept := series("1", 100), series("2", 100), series("3", 300), series("4", 400)
	passOver(t, s, "src",
		report{a, []mediasource.Item{episode("1", 1, 1, "/tv/a/s01e01.mkv")}},
		report{b, []mediasource.Item{episode("1", 1, 1, "/tv/b/s01e01.mkv")}},
		report{lone, []mediasource.Item{episode("1", 1, 1, "/tv/c/s01e01.mkv")}},
		report{kept, []mediasource.Item{episode("1", 1, 1, "/tv/d/s01e01.mkv")}})
	p := batchPass(t, s, "src", kept)
	observe(t, s, "src", p, preservedOf(kept), unplaced(episode("1", 1, 1, "/tv/d/s01e01.mkv")))
	finish(t, s, "src", p)
	passOver(t, s, "other", report{series("9", 900), nil}, report{series("8", 900), nil})

	got, err := s.SourceConditions(t.Context(), "src")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("conflicts", func(t *testing.T) {
		if got.Conflicts != 1 {
			t.Errorf("%d conflicts, want the one set of series 1 and 2", got.Conflicts)
		}
	})
	t.Run("preserved", func(t *testing.T) {
		want := []PreservedRoot{{Root: kept.Native, Cause: mediasource.Unauthorized, Scheme: media.TVDB, Title: "Series 4"}}
		if !slices.Equal(got.Preserved, want) {
			t.Errorf("preserved %+v, want %+v", got.Preserved, want)
		}
	})
	t.Run("preserved by another scheme's catalogue", func(t *testing.T) {
		moved := kept
		moved.Scheme, moved.External = media.TMDB, media.ExternalIDs{TVDB: 400, TMDB: 4000}
		moved.Order = mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: "5acf93ef"}
		p := batchPass(t, s, "src", moved)
		observe(t, s, "src", p, preservedOf(moved), unplaced(episode("1", 1, 1, "/tv/d/s01e01.mkv")))
		finish(t, s, "src", p)
		got, err := s.SourceConditions(t.Context(), "src")
		if err != nil {
			t.Fatal(err)
		}
		want := []PreservedRoot{{Root: kept.Native, Cause: mediasource.Unauthorized, Scheme: media.TMDB, Title: "Series 4"}}
		if !slices.Equal(got.Preserved, want) {
			t.Errorf("preserved %+v, want the scheme of the catalogue that refused, %+v", got.Preserved, want)
		}
		row, _ := rootStored(t, s, "src", &kept)
		if media.Scheme(row.Scheme) != media.TVDB {
			t.Errorf("stored scheme %d, want the TVDB row kept unchanged", row.Scheme)
		}
		k := epKey(t, 400, 1, 1)
		_, root, found, err := s.Item(t.Context(), k)
		if err != nil || !found || !root.Outcome.Preserved || root.Outcome.Cause == nil || root.Outcome.Cause.Cause != mediasource.Unauthorized || !errors.Is(root.Outcome.Cause, mediasource.ErrOrderUnavailable) {
			t.Errorf("Item(%s) = %v %v, outcome %+v; want its root preserved, its token refused", k, found, err, root.Outcome)
		}
	})
	t.Run("another scope", func(t *testing.T) {
		reconcile(t, s, "src", prints(1, 2))
		got, err := s.SourceConditions(t.Context(), "src")
		if err != nil {
			t.Fatal(err)
		}
		if got.Conflicts != 0 || len(got.Preserved) != 0 {
			t.Errorf("after a scope bump %+v, want none of the hidden rows", got)
		}
	})
}

func TestRereadRoots(t *testing.T) {
	s, _ := newLibrary(t, "src", "other")
	reconcile(t, s, "src", prints(1, 1))
	tmdb := func(id string, o mediasource.Order) mediasource.Root {
		r := series(id, 0)
		r.Scheme, r.External, r.Order = media.TMDB, media.ExternalIDs{TMDB: 1000}, o
		return r
	}
	group := mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: "5acf93ef"}
	tvdbDVD := series("6", 600)
	tvdbDVD.Order = mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: "dvd"}
	moved := series("4", 400)
	passOver(t, s, "src",
		report{series("1", 100), nil},
		report{tmdb("2", group), nil},
		report{tmdb("3", mediasource.Order{ID: "alt", Label: "Alternate"}), nil},
		report{moved, nil},
		report{tmdb("5", mediasource.Order{ID: "aired", Label: "Aired", KeyOrder: true}), nil},
		report{tvdbDVD, nil})
	movedTMDB := tmdb("4", group)
	p := batchPass(t, s, "src", movedTMDB)
	observe(t, s, "src", p, preservedOf(movedTMDB))
	finish(t, s, "src", p)
	passOver(t, s, "other", report{tmdb("2", group), nil})

	refs := func(ids ...string) []mediasource.NativeRef {
		out := make([]mediasource.NativeRef, len(ids))
		for i, id := range ids {
			out[i] = mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Episode}
		}
		return out
	}
	for _, tc := range []struct {
		want   []mediasource.NativeRef
		scheme media.Scheme
	}{
		{scheme: media.TMDB, want: refs("2", "4")},
		{scheme: media.TVDB, want: refs("6")},
		{scheme: media.IMDb, want: nil},
	} {
		got, err := s.RereadRoots(t.Context(), "src", tc.scheme)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("RereadRoots(%v) = %v, %v; want %v: the roots its catalogue preserved, and its own in a catalogue order other than the key one", tc.scheme, got, err, tc.want)
		}
	}
	reconcile(t, s, "src", prints(1, 2))
	if got, err := s.RereadRoots(t.Context(), "src", media.TMDB); err != nil || len(got) != 0 {
		t.Errorf("after a scope bump RereadRoots = %v, %v; want none of the hidden rows", got, err)
	}
}

func TestSourceConditionsDecodesOnlyPreservedRoots(t *testing.T) {
	path := tempPath(t)
	s, _ := libraryStore(t, path, "src")
	reconcile(t, s, "src", prints(1, 1))
	kept, ep := series("0", 1000), episode("1", 1, 1, "/tv/kept/s01e01.mkv")
	rs := []report{{kept, []mediasource.Item{ep}}}
	for i := 1; i <= 40; i++ {
		rs = append(rs, report{series(strconv.Itoa(i), uint64(i)), nil})
	}
	passOver(t, s, "src", rs...)
	p := batchPass(t, s, "src", kept)
	observe(t, s, "src", p, preservedOf(kept), unplaced(ep))
	finish(t, s, "src", p)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Every copy of each read root's row, live or on a freed page, stops
	// decoding (its claimants row spells the title without the link), so
	// only a read that skips them answers.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 40; i++ {
		title := `"title":"Series ` + strconv.Itoa(i) + `","link"`
		if !bytes.Contains(b, []byte(title)) {
			t.Fatalf("%s is not in the file", title)
		}
		b = bytes.ReplaceAll(b, []byte(title), []byte(`"title":9Series `+strconv.Itoa(i)+`","link"`))
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s = mustOpen(t, path, productionConfig())
	got, err := s.SourceConditions(t.Context(), "src")
	if err != nil {
		t.Fatalf("SourceConditions decoded a read root: %v", err)
	}
	want := []PreservedRoot{{Root: kept.Native, Cause: mediasource.Unauthorized, Scheme: media.TVDB, Title: "Series 0"}}
	if !slices.Equal(got.Preserved, want) || got.Conflicts != 0 {
		t.Errorf("conditions %+v, want only %+v preserved", got, want)
	}
}

// preservedIndexed lists the roots of src the preserved index holds, of
// any scope.
func preservedIndexed(t *testing.T, s *Store, src media.SourceID) []mediasource.NativeRef {
	t.Helper()
	var out []mediasource.NativeRef
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) error {
		return s.t.preserved.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(_ []byte, rr rootRef, _ []byte) (bool, error) {
			out = append(out, rr.Root)
			return true, nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPreservedIndexFollowsTheRow(t *testing.T) {
	s, _ := newLibrary(t, "src")
	reconcile(t, s, "src", prints(1, 1))
	a, b := series("1", 100), series("2", 200)
	ea, eb := episode("1", 1, 1, "/tv/a/s01e01.mkv"), episode("1", 1, 1, "/tv/b/s01e01.mkv")
	passOver(t, s, "src", report{a, []mediasource.Item{ea}}, report{b, []mediasource.Item{eb}})
	if got := preservedIndexed(t, s, "src"); len(got) != 0 {
		t.Fatalf("after a read pass the index holds %v, want none", got)
	}
	p := batchPass(t, s, "src", a)
	observe(t, s, "src", p, preservedOf(a), unplaced(ea))
	if got := preservedIndexed(t, s, "src"); !slices.Equal(got, []mediasource.NativeRef{a.Native}) {
		t.Errorf("after the write preserving %s the index holds %v, want only it", a.Native.ID, got)
	}
	finish(t, s, "src", p)
	p = batchPass(t, s, "src", a)
	observe(t, s, "src", p, a, ea)
	if got := preservedIndexed(t, s, "src"); len(got) != 0 {
		t.Errorf("after the write reading %s again the index holds %v, want none", a.Native.ID, got)
	}
	finish(t, s, "src", p)
}
