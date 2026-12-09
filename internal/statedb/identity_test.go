package statedb

import (
	"maps"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func tmdbSeries(id string, tmdb uint64) mediasource.Root {
	r := series(id, 0)
	r.External, r.Scheme = media.ExternalIDs{TMDB: tmdb}, media.TMDB
	return r
}

func tmdbEpisode(native string, season, ep int, path string) mediasource.Item {
	it := episode(native, season, ep, path)
	it.Numbering.Scheme = media.TMDB
	return it
}

func unidentifiedOf(t *testing.T, s *Store) []UnidentifiedRow {
	t.Helper()
	rows, _, err := s.Unidentified(t.Context(), "", 500)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// reasonsOf is each unidentified item's reason by its root's native id.
func reasonsOf(t *testing.T, s *Store) map[mediasource.NativeID]mediasource.Reason {
	t.Helper()
	out := map[mediasource.NativeID]mediasource.Reason{}
	for _, r := range unidentifiedOf(t, s) {
		out[r.Root.Native.ID] = r.Item.Unidentified
	}
	return out
}

func claimantsOf(t *testing.T, s *Store, k claimKey) []mediasource.NativeID {
	t.Helper()
	row, _ := getRow(t, s, s.t.claimants, k)
	var out []mediasource.NativeID
	for _, c := range row.Roots {
		out = append(out, c.Root)
	}
	return out
}

// TestNoConflictAcrossKindsOrSources: a film and a series sharing a TMDB
// number, and two sources claiming one title, are no conflict.
func TestNoConflictAcrossKindsOrSources(t *testing.T) {
	t.Run("film and series with one TMDB number", func(t *testing.T) {
		s, _ := newLibrary(t, "arr")
		passOver(t, s, "arr",
			report{movie("m", 500), []mediasource.Item{film("m", "/movies/M.mkv")}},
			report{tmdbSeries("x", 500), []mediasource.Item{tmdbEpisode("e1", 1, 1, "/tv/X/e1.mkv")}})
		if rows := unidentifiedOf(t, s); len(rows) != 0 {
			t.Errorf("unidentified %+v, want none", rows)
		}
		for _, k := range []media.Key{movieKey(t, 500), mustKey(t, "tmdbtv-500-s01e01")} {
			if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Inst == 0 {
				t.Errorf("%s = %+v found %v, want keyed on an instance", k, rec, found)
			}
		}
	})
	t.Run("two sources claiming one title", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr", "sonarr-4k")
		passOver(t, s, "sonarr", report{series("1", 100), []mediasource.Item{episode("1", 1, 1, "/tv/S/e1.mkv")}})
		passOver(t, s, "sonarr-4k", report{series("9", 100), []mediasource.Item{episode("1", 1, 1, "/tv/S4K/e1.mkv")}})
		if rows := unidentifiedOf(t, s); len(rows) != 0 {
			t.Errorf("unidentified %+v, want none: an overlap", rows)
		}
		if _, found := getRow(t, s, s.t.overlaps, itemRef{Source: "sonarr-4k", Root: series("9", 100).Native, Item: "1"}); !found {
			t.Error("no overlap for the second source's claim")
		}
	})
}

// TestConflictClaimantSet: three roots of one source claiming tvdb 100 are
// all unidentified with reason conflict; reduced to two they stay blocked,
// reduced to one the last is keyed again with its locks back.
func TestConflictClaimantSet(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	a, b, c := series("a", 100), series("b", 100), series("c", 100)
	a.Title, b.Title, c.Title = "Show", "Show (2011)", "Show (2020)"
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	eb := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	ec := []mediasource.Item{episode("c1", 1, 1, "/tv/C/e1.mkv")}
	k := epKey(t, 100, 1, 1)
	ck := claimKey{Source: "sonarr", Kind: media.Episode, Scheme: media.TVDB, ID: 100}

	passOver(t, s, "sonarr", report{a, ea})
	rec, _, _ := holderOf(t, s, k)
	planned := pendingDeliver(t, InstanceID(rec.Inst), "S01E01.fr.srt", 2, k)
	update(t, s, putLock(s, k, lockedAt))

	passOver(t, s, "sonarr", report{a, ea}, report{b, eb}, report{c, ec})
	want := map[mediasource.NativeID]mediasource.Reason{"a": mediasource.ReasonConflict, "b": mediasource.ReasonConflict, "c": mediasource.ReasonConflict}
	if got := reasonsOf(t, s); !maps.Equal(got, want) {
		t.Errorf("reasons %v, want %v", got, want)
	}
	if got := claimantsOf(t, s, ck); !slices.Equal(got, []mediasource.NativeID{"a", "b", "c"}) {
		t.Errorf("claimants %v, want a, b, c", got)
	}
	for _, r := range unidentifiedOf(t, s) {
		if r.Root.Native.ID != "a" {
			continue
		}
		var others []string
		for _, o := range r.Others {
			others = append(others, o.Title)
		}
		if !slices.Equal(others, []string{"Show (2011)", "Show (2020)"}) {
			t.Errorf("a's others %v, want the two other claimants' titles", others)
		}
	}
	if rec, _, found := holderOf(t, s, k); found && !rec.Held {
		t.Errorf("the disputed key is claimed: %+v", rec)
	}
	if !hasLock(t, s, k) {
		t.Error("the conflict dropped the disputed key's lock")
	}
	if err := s.BeginDeliver(t.Context(), planned); err == nil {
		t.Error("BeginDeliver staged a write planned before the conflict")
	}

	c.External.TVDB = 101
	passOver(t, s, "sonarr", report{a, ea}, report{b, eb}, report{c, ec})
	want = map[mediasource.NativeID]mediasource.Reason{"a": mediasource.ReasonConflict, "b": mediasource.ReasonConflict}
	if got := reasonsOf(t, s); !maps.Equal(got, want) {
		t.Errorf("reduced to two: reasons %v, want %v", got, want)
	}

	passOver(t, s, "sonarr", report{a, ea}, report{c, ec})
	if rows := unidentifiedOf(t, s); len(rows) != 0 {
		t.Errorf("reduced to one: unidentified %+v, want none", rows)
	}
	if got := claimantsOf(t, s, ck); !slices.Equal(got, []mediasource.NativeID{"a"}) {
		t.Errorf("claimants %v, want a alone", got)
	}
	if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Item != "a1" || rec.Inst == 0 {
		t.Errorf("record %+v found %v, want a's a1 keyed", rec, found)
	}
	if !hasLock(t, s, k) {
		t.Error("the released key lost its lock")
	}
}

// TestConflictReleasedInTheSameWrite: the last claimant is keyed again in
// the write that ends the conflict, though it was observed earlier.
func TestConflictReleasedInTheSameWrite(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	a, b := series("a", 100), series("b", 100)
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	eb := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	passOver(t, s, "sonarr", report{a, ea}, report{b, eb})
	p := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", p, a, ea...)
	b.External.TVDB = 0
	b.Scheme, b.Unidentified = media.None, mediasource.ReasonNoID
	for i := range eb {
		eb[i].Numbering = media.Numbering{}
		eb[i].Unidentified = mediasource.ReasonNoID
	}
	observe(t, s, "sonarr", p, b, eb...)
	want := map[mediasource.NativeID]mediasource.Reason{"b": mediasource.ReasonNoID}
	if got := reasonsOf(t, s); !maps.Equal(got, want) {
		t.Errorf("reasons %v, want %v", got, want)
	}
	if rec, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found || rec.Item != "a1" || rec.Inst == 0 {
		t.Errorf("record %+v found %v, want a's a1 keyed before the pass ends", rec, found)
	}
	finish(t, s, "sonarr", p)
}

// TestConflictEndsWithTheRoot: a claimant's root retired at the walk's end
// releases the last one.
func TestConflictEndsWithTheRoot(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	passOver(t, s, "sonarr", report{series("a", 100), ea}, report{series("b", 100), []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}})
	passOver(t, s, "sonarr", report{series("a", 100), ea})
	if rows := unidentifiedOf(t, s); len(rows) != 0 {
		t.Errorf("unidentified %+v, want none", rows)
	}
	if rec, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found || rec.Item != "a1" {
		t.Errorf("record %+v found %v, want a's a1", rec, found)
	}
	if n := countRows(t, s, s.t.claimants, nil); n != 1 {
		t.Errorf("%d claimant sets, want a's alone", n)
	}
}

// TestDuplicateWinner: two cuts of one movie, listed in either order, keep
// the lowest Variant and list the other as duplicate.
func TestDuplicateWinner(t *testing.T) {
	cut := func(variant, path string) mediasource.Item {
		it := film("42", path)
		it.Variant = mediasource.NativeID(variant)
		return it
	}
	a, b := cut("7", "/movies/M/theatrical.mkv"), cut("12", "/movies/M/extended.mkv")
	for _, order := range [][]mediasource.Item{{a, b}, {b, a}} {
		s, _ := newLibrary(t, "radarr")
		passOver(t, s, "radarr", report{movie("42", 42), order})
		_, inst, found := holderOf(t, s, movieKey(t, 42))
		if !found || inst.Variant != "12" || inst.VideoPath != "/movies/M/extended.mkv" {
			t.Errorf("listed %s first: the key is on %+v, want Variant 12", order[0].Variant, inst)
		}
		rows := unidentifiedOf(t, s)
		if len(rows) != 1 || rows[0].Item.Variant != "7" || rows[0].Item.Unidentified != mediasource.ReasonDuplicate {
			t.Errorf("listed %s first: unidentified %+v, want Variant 7 as duplicate", order[0].Variant, rows)
		}
	}
}

// TestReasonPrecedence: a conflict comes before the item's own reason and
// before duplicate; the second path of one key in one pass is duplicate.
func TestReasonPrecedence(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	unnumbered := episode("a2", 0, 0, "/tv/A/x.mkv")
	unnumbered.Numbering, unnumbered.Unidentified = media.Numbering{}, mediasource.ReasonNoNumber
	passOver(t, s, "sonarr",
		report{series("a", 100), []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv"), unnumbered, episode("a3", 1, 1, "/tv/A/e1b.mkv")}},
		report{series("b", 100), []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}})
	for _, r := range unidentifiedOf(t, s) {
		if r.Item.Unidentified != mediasource.ReasonConflict {
			t.Errorf("%s's %s: reason %d, want conflict", r.Root.Native.ID, r.Item.Native, r.Item.Unidentified)
		}
	}
	passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv"), unnumbered, episode("a3", 1, 1, "/tv/A/e1b.mkv")}})
	got := map[mediasource.NativeID]mediasource.Reason{}
	for _, r := range unidentifiedOf(t, s) {
		got[r.Item.Native] = r.Item.Unidentified
	}
	want := map[mediasource.NativeID]mediasource.Reason{"a2": mediasource.ReasonNoNumber, "a3": mediasource.ReasonDuplicate}
	if !maps.Equal(got, want) {
		t.Errorf("reasons %v, want %v", got, want)
	}
}

// TestConflictEndsUnderAPreservedRoot: the last claimant, preserved, loses
// the conflict at once and is keyed by the observation that reads it.
func TestConflictEndsUnderAPreservedRoot(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	passOver(t, s, "sonarr", report{series("a", 100), ea}, report{series("b", 100), []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}})
	passOver(t, s, "sonarr", report{preservedOf(series("a", 100)), ea})
	if rows := unidentifiedOf(t, s); len(rows) != 1 || rows[0].Root.Native.ID != "a" || rows[0].Item.Unidentified != mediasource.ReasonNone {
		t.Errorf("unidentified %+v, want a's a1 waiting with no conflict", rows)
	}
	passOver(t, s, "sonarr", report{series("a", 100), ea})
	if rec, _, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found || rec.Item != "a1" || rec.Inst == 0 {
		t.Errorf("record %+v found %v, want a's a1 keyed once read", rec, found)
	}
}

// TestClaimantsGoWithTheSource: removing a source drops its claimant sets.
func TestClaimantsGoWithTheSource(t *testing.T) {
	s, _ := newLibrary(t, "sonarr")
	passOver(t, s, "sonarr", report{series("a", 100), nil}, report{series("b", 100), nil})
	activate(t, s, Activation{Sources: nil, Languages: policyOf(t, "en")})
	if n := countRows(t, s, s.t.claimants, nil); n != 0 {
		t.Errorf("%d claimant sets left, want none", n)
	}
}
