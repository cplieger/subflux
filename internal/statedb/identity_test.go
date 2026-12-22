package statedb

import (
	"maps"
	"slices"
	"strconv"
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
	t.Parallel()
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
	t.Parallel()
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
	if err := s.BeginDeliver(t.Context(), videoOf(t, s, planned.Record.Inst), planned); err == nil {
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// TestConflictEndsUnderAPreservedRoot: when the conflict ends and the last
// claimant is preserved, its items go back to their state before the
// conflict: a keyed one is keyed again with its lock and managed file
// under the id its root claims, one the conflict's reads gave a reason or
// an unidentified one keeps its reason, one first seen during the
// conflict is not stored, and no row shows a reason outside the seven,
// whichever of the two roots the pass reads first.
func TestConflictEndsUnderAPreservedRoot(t *testing.T) {
	t.Parallel()
	a1 := withVariant(episode("a1", 1, 1, "/tv/A/e1.mkv"), "f1")
	a1b := at(withVariant(a1, "f2"), "/tv/A/e1b.mkv")
	a2 := unplaced(episode("a2", 0, 0, "/tv/A/x.mkv"))
	a2.Unidentified = mediasource.ReasonNoNumber
	a3 := episode("a3", 1, 3, "/tv/A/e3.mkv")
	a4 := episode("a4", 1, 4, "")
	a5 := episode("a5", 1, 5, "/tv/A/e5.mkv")
	a5lost := unplaced(a5)
	a5lost.Unidentified = mediasource.ReasonNoNumber
	b := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	k, k3, k4, k5, stale4 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 3), epKey(t, 100, 1, 4), epKey(t, 100, 1, 5), epKey(t, 50, 1, 4)
	for _, bFirst := range []bool{false, true} {
		t.Run("b read first "+strconv.FormatBool(bFirst), func(t *testing.T) {
			s, _ := newLibrary(t, "sonarr")
			passOver(t, s, "sonarr", report{series("a", 50), []mediasource.Item{a1, a1b, a2, a4, a5}})
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1, a1b, a2, a4, a5}})
			if _, held := holdOf(t, s, stale4); !held {
				t.Fatal("the id correction left no hold of a4's old key")
			}
			rec, _, _ := holderOf(t, s, k)
			inst := InstanceID(rec.Inst)
			deliver(t, s, pendingDeliver(t, inst, "e1.en.srt", 1, k))
			update(t, s, putLock(s, k, lockedAt))
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1, a1b, a2, a4, a5lost}}, report{series("b", 100), b})
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1, a1b, a2, a3, a4, a5lost}}, report{series("b", 100), b})

			ra, rb := report{preservedOf(series("a", 100)), []mediasource.Item{a1, a1b, a2, a3, a4, a5lost}}, report{series("b", 200), b}
			if bFirst {
				ra, rb = rb, ra
			}
			passOver(t, s, "sonarr", ra, rb)
			got := map[string]mediasource.Reason{}
			for _, r := range unidentifiedOf(t, s) {
				if r.Item.Unidentified == mediasource.ReasonNone {
					t.Errorf("%s's %s is unidentified with no reason", r.Root.Native.ID, r.Item.Native)
				}
				got[string(r.Item.Native)+"/"+string(r.Item.Variant)] = r.Item.Unidentified
			}
			want := map[string]mediasource.Reason{"a1/f2": mediasource.ReasonDuplicate, "a2/": mediasource.ReasonNoNumber, "a5/": mediasource.ReasonNoNumber}
			if !maps.Equal(got, want) {
				t.Errorf("reasons %v, want %v", got, want)
			}
			if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Item != "a1" || InstanceID(rec.Inst) != inst {
				t.Errorf("record %+v found %v, want a1 keyed again on instance %d", rec, found, inst)
			}
			if !hasLock(t, s, k) || filesOf(t, s, inst) != 1 {
				t.Errorf("lock %v, %d managed files; want the lock and the file back", hasLock(t, s, k), filesOf(t, s, inst))
			}
			if _, held := holdOf(t, s, k); held {
				t.Error("the restored key is still held")
			}
			if rec, _, found := holderOf(t, s, k4); !found || rec.Held || rec.Item != "a4" {
				t.Errorf("no-video record %+v found %v, want a4 keyed again", rec, found)
			}
			if rec, _, found := holderOf(t, s, stale4); !found || !rec.Held {
				t.Errorf("a4's old key %+v found %v, want it still held", rec, found)
			}
			if rec, _, found := holderOf(t, s, k5); !found || !rec.Held {
				t.Errorf("a5's key %+v found %v, want it held while a5 has no number", rec, found)
			}
			if sg, found := sightingOf(t, s, "sonarr", series("a", 100), "a3"); found {
				t.Errorf("a3, first seen during the conflict, is stored: %+v", sg)
			}
			if rec, _, found := holderOf(t, s, k3); found {
				t.Errorf("a3's key has record %+v, want none before a read reaches a", rec)
			}
		})
	}
}

// TestFirstSeenInAConflict: an episode first reported while its series'
// id is in conflict has no state from before it, so when the conflict
// ends under a preserved root it is not stored, with or without a
// reason, whichever root the pass reads first; a read of the root in that
// pass admits it.
func TestFirstSeenInAConflict(t *testing.T) {
	t.Parallel()
	a1 := episode("a1", 1, 1, "/tv/A/e1.mkv")
	a3 := episode("a3", 1, 3, "/tv/A/e3.mkv")
	a6 := unplaced(episode("a6", 0, 0, "/tv/A/x.mkv"))
	a6.Unidentified = mediasource.ReasonNoNumber
	listed := []mediasource.Item{a1, a3, a6}
	b := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	k1, k3 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 3)
	preserved, read, gone := report{preservedOf(series("a", 100)), listed}, report{series("a", 100), listed}, report{series("b", 200), b}
	for _, c := range []struct {
		name     string
		ending   []report
		admitted bool
	}{
		{"preserved, read first", []report{preserved, gone}, false},
		{"preserved, read last", []report{gone, preserved}, false},
		{"read first", []report{read, gone}, true},
		{"read last", []report{gone, read}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newLibrary(t, "sonarr")
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1}})
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1}}, report{series("b", 100), b})
			passOver(t, s, "sonarr", report{series("a", 100), listed}, report{series("b", 100), b})
			passOver(t, s, "sonarr", c.ending...)
			if rec, _, found := holderOf(t, s, k1); !found || rec.Held || rec.Item != "a1" {
				t.Errorf("a1's key %+v found %v, want a1 keyed again", rec, found)
			}
			sg3, found3 := sightingOf(t, s, "sonarr", series("a", 100), "a3")
			sg6, found6 := sightingOf(t, s, "sonarr", series("a", 100), "a6")
			rec3, _, keyed3 := holderOf(t, s, k3)
			if !c.admitted {
				if found3 || found6 || keyed3 {
					t.Errorf("a3 %+v (%v), a6 %+v (%v), a3's record %+v (%v); want none stored", sg3, found3, sg6, found6, rec3, keyed3)
				}
				return
			}
			if !keyed3 || rec3.Held || rec3.Item != "a3" || !found3 || sg3.Key == nil {
				t.Errorf("a3's record %+v found %v, sighting %+v; want a3 keyed", rec3, keyed3, sg3)
			}
			if !found6 || sg6.Conflict || mediasource.Reason(sg6.Reason) != mediasource.ReasonNoNumber {
				t.Errorf("a6 %+v found %v, want it listed with no number", sg6, found6)
			}
		})
	}
}

// TestConflictRestoresTheKeyItHeld: an episode with no file renumbered
// before a conflict leaves its old key held beside the one the conflict
// holds; when the conflict ends under a preserved root it claims the key
// the conflict took from it, whichever root the pass reads first.
func TestConflictRestoresTheKeyItHeld(t *testing.T) {
	t.Parallel()
	b := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	k1, k2 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 2)
	for _, bFirst := range []bool{false, true} {
		t.Run("b read first "+strconv.FormatBool(bFirst), func(t *testing.T) {
			s, _ := newLibrary(t, "sonarr")
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{episode("a4", 1, 1, "")}})
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{episode("a4", 1, 2, "")}})
			if _, held := holdOf(t, s, k1); !held {
				t.Fatal("the renumbering left no hold of the old key")
			}
			update(t, s, putLock(s, k2, lockedAt))
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{episode("a4", 1, 2, "")}}, report{series("b", 100), b})
			ra, rb := report{preservedOf(series("a", 100)), []mediasource.Item{unplaced(episode("a4", 1, 2, ""))}}, report{series("b", 200), b}
			if bFirst {
				ra, rb = rb, ra
			}
			passOver(t, s, "sonarr", ra, rb)
			if rec, _, found := holderOf(t, s, k2); !found || rec.Held || rec.Item != "a4" {
				t.Errorf("S01E02 %+v found %v, want a4's record again", rec, found)
			}
			if _, held := holdOf(t, s, k2); held || !hasLock(t, s, k2) {
				t.Errorf("S01E02 held %v, lock %v; want its hold ended and its lock kept", held, hasLock(t, s, k2))
			}
			if rec, _, found := holderOf(t, s, k1); !found || !rec.Held {
				t.Errorf("S01E01 %+v found %v, want it still held", rec, found)
			}
		})
	}
}

// TestConflictEndsOnAFileWithNoPath: a held key a claim takes back names
// an instance only when its key is on it. When an episode's file id comes
// with no video path, the key is a no-video record again; when another
// source took the held file through another episode, the key stays held.
func TestConflictEndsOnAFileWithNoPath(t *testing.T) {
	t.Parallel()
	b := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	k := epKey(t, 100, 1, 1)
	for _, bFirst := range []bool{false, true} {
		t.Run("no video path, b read first "+strconv.FormatBool(bFirst), func(t *testing.T) {
			s, _ := newLibrary(t, "sonarr")
			a1 := withVariant(episode("a1", 1, 1, "/tv/A/e1.mkv"), "f1")
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1}})
			update(t, s, putLock(s, k, lockedAt))
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{a1}}, report{series("b", 100), b})
			pathless := at(a1, "")
			passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{pathless}}, report{series("b", 100), b})
			ra, rb := report{preservedOf(series("a", 100)), []mediasource.Item{unplaced(pathless)}}, report{series("b", 200), b}
			if bFirst {
				ra, rb = rb, ra
			}
			passOver(t, s, "sonarr", ra, rb)
			checkInjective(t, s, nil)
			if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Item != "a1" || rec.Inst != 0 {
				t.Errorf("record %+v found %v, want a1's record with no video", rec, found)
			}
			if _, held := holdOf(t, s, k); held || !hasLock(t, s, k) {
				t.Errorf("held %v, lock %v; want the hold ended and the lock kept", held, hasLock(t, s, k))
			}
		})
	}
	t.Run("a file another source took", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr", "sonarr-4k")
		p := "/tv/A/e1e2.mkv"
		ea := []mediasource.Item{withVariant(episode("a1", 1, 1, p), "f1"), withVariant(episode("a2", 1, 2, p), "f1")}
		k2 := epKey(t, 100, 1, 2)
		passOver(t, s, "sonarr", report{series("a", 100), ea})
		passOver(t, s, "sonarr-4k", report{series("u", 100), []mediasource.Item{withVariant(episode("u1", 1, 1, p), "g1")}})
		update(t, s, putLock(s, k2, lockedAt))
		passOver(t, s, "sonarr", report{series("a", 100), ea}, report{series("b", 100), b})
		passOver(t, s, "sonarr", report{preservedOf(series("a", 100)), []mediasource.Item{unplaced(ea[0]), unplaced(ea[1])}}, report{series("b", 200), b})
		checkInjective(t, s, nil)
		if rec, _, found := holderOf(t, s, k2); !found || !rec.Held {
			t.Errorf("S01E02 %+v found %v, want it held", rec, found)
		}
		if _, held := holdOf(t, s, k2); !held || !hasLock(t, s, k2) {
			t.Errorf("S01E02 hold %v, lock %v; want both kept", held, hasLock(t, s, k2))
		}
	})
}

// TestUpgradeListedOnce: an upgrade of an episode the Unidentified page
// lists shows it once during the scan that sees it, also when a conflict
// ending in that scan replays the root.
func TestUpgradeListedOnce(t *testing.T) {
	t.Parallel()
	f1 := withVariant(episode("e1", 1, 1, "/tv/X/e1.mkv"), "f1")
	f2 := at(withVariant(f1, "f2"), "/tv/X/e1b.mkv")
	t.Run("an unidentified episode", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		passOver(t, s, "sonarr", report{series("x", 0), []mediasource.Item{f1}})
		p := wholePass(t, s, "sonarr")
		observe(t, s, "sonarr", p, series("x", 0), f2)
		if rows := unidentifiedOf(t, s); len(rows) != 1 || rows[0].Item.Variant != "f2" {
			t.Errorf("mid-scan unidentified %+v, want e1 once, at f2", rows)
		}
		finish(t, s, "sonarr", p)
	})
	t.Run("a conflict ending in the same scan", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		b := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
		passOver(t, s, "sonarr", report{series("a", 100), []mediasource.Item{f1}}, report{series("b", 100), b})
		p := wholePass(t, s, "sonarr")
		observe(t, s, "sonarr", p, series("a", 100), f2)
		observe(t, s, "sonarr", p, series("b", 200), b...)
		if rows := unidentifiedOf(t, s); len(rows) != 0 {
			t.Errorf("mid-scan unidentified %+v, want none", rows)
		}
		if _, inst, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found || inst.Variant != "f2" || inst.VideoPath != f2.VideoPath {
			t.Errorf("the key is on %+v found %v, want the upgraded file", inst, found)
		}
		finish(t, s, "sonarr", p)
	})
}

// TestClaimantChangeMarks: a change to the claimant data a conflict row
// shows, a title or the set's members, marks the Unidentified page, though
// the changed root lists nothing.
func TestClaimantChangeMarks(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	a, b, c := series("a", 100), series("b", 100), series("c", 100)
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	eb := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	passOver(t, s, "sonarr", report{a, ea}, report{b, eb})
	step := func(name string, want bool, rs ...report) {
		t.Helper()
		after := headRev(t, s)
		passOver(t, s, "sonarr", rs...)
		if got := slices.Contains(since(t, s, after).Marks, MarkUnidentified); got != want {
			t.Errorf("%s: unidentified mark %v, want %v", name, got, want)
		}
	}
	step("unchanged", false, report{a, ea}, report{b, eb})
	step("a claimant with no items joins", true, report{a, ea}, report{b, eb}, report{c, nil})
	c.Title = "Renamed"
	step("a claimant with no items renamed", true, report{a, ea}, report{b, eb}, report{c, nil})
	for _, r := range unidentifiedOf(t, s) {
		if r.Root.Native.ID != "b" {
			continue
		}
		var others []string
		for _, o := range r.Others {
			others = append(others, o.Title)
		}
		if !slices.Equal(others, []string{a.Title, "Renamed"}) {
			t.Errorf("b's others %v, want a and c as Renamed", others)
		}
	}
	step("a claimant with no items leaves", true, report{a, ea}, report{b, eb})
}

// TestClaimantsGoWithTheSource: removing a source drops its claimant sets.
func TestClaimantsGoWithTheSource(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	passOver(t, s, "sonarr", report{series("a", 100), nil}, report{series("b", 100), nil})
	activate(t, s, Activation{Sources: nil, Languages: policyOf(t, "en")})
	if n := countRows(t, s, s.t.claimants, nil); n != 0 {
		t.Errorf("%d claimant sets left, want none", n)
	}
}
