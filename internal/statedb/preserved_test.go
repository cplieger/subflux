package statedb

import (
	"errors"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// preservedOf is r as the Set yields it when its catalogue refused the
// token.
func preservedOf(r mediasource.Root) mediasource.Root {
	r.Outcome = mediasource.Outcome{Preserved: true, Cause: &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: mediasource.ErrOrderUnavailable}}
	return r
}

// unplaced is it as a preserved root yields it: no key numbering.
func unplaced(it mediasource.Item) mediasource.Item {
	it.Numbering = media.Numbering{}
	return it
}

// ackAll acknowledges every queued work row.
func ackAll(t *testing.T, s *Store) {
	t.Helper()
	if err := s.AckWork(t.Context(), nextWork(t, s, maxWorkLimit)); err != nil {
		t.Fatal(err)
	}
}

func rootStored(t *testing.T, s *Store, src media.SourceID, r *mediasource.Root) (rootRow, bool) {
	t.Helper()
	return getRow(t, s, s.t.roots, rootRef{Source: src, Root: r.Native})
}

func TestPreservedRootKeepsWhatIsStored(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "src")
	a, b, fresh := series("1", 100), series("2", 200), series("3", 300)
	e1 := episode("1", 1, 1, "/tv/a/s01e01.mkv")
	f1 := episode("1", 1, 1, "/tv/b/s01e01.mkv")
	passOver(t, s, "src", report{a, []mediasource.Item{e1}}, report{b, []mediasource.Item{f1}})
	ackAll(t, s)
	k := epKey(t, 100, 1, 1)
	_, inst0, _ := holderOf(t, s, k)
	sg0, _ := sightingOf(t, s, "src", a, "1")

	// The file moved and was tagged excluded, and a new episode appeared,
	// while the catalogue could not place the order.
	moved := unplaced(e1)
	moved.VideoPath, moved.Excluded = "/tv/a/replaced.mkv", true
	p := wholePass(t, s, "src")
	observe(t, s, "src", p, preservedOf(a), moved, unplaced(episode("2", 1, 2, "/tv/a/s01e02.mkv")))
	observe(t, s, "src", p, preservedOf(fresh), unplaced(episode("1", 1, 1, "/tv/c/s01e01.mkv")))
	observe(t, s, "src", p, b, f1)
	finish(t, s, "src", p)

	rec, inst, found := holderOf(t, s, k)
	if !found || inst.VideoPath != inst0.VideoPath || rec.ref() != (itemRef{Source: "src", Root: a.Native, Item: "1"}) {
		t.Fatalf("holder of %s = %v at %q, want the stored item at %q", k, found, inst.VideoPath, inst0.VideoPath)
	}
	sg, _ := sightingOf(t, s, "src", a, "1")
	want := sg0
	want.Excluded = true
	if !sameRow(sightingCodec, &sg, &want) {
		t.Errorf("sighting %+v, want the stored one %+v, its exclusion the source's", sg, want)
	}
	if _, found := sightingOf(t, s, "src", a, "2"); found {
		t.Error("a first-seen episode under a preserved root was written")
	}
	if _, found := rootStored(t, s, "src", &fresh); found {
		t.Error("a first-seen preserved root was written")
	}
	if row, _ := rootStored(t, s, "src", &a); row.Preserved == 0 {
		t.Error("the stored root is not marked preserved")
	}
	if _, root, found, err := s.Item(t.Context(), k); err != nil || !found || !root.Outcome.Preserved || root.Outcome.Cause == nil || root.Outcome.Cause.Cause != mediasource.Unauthorized || !errors.Is(root.Outcome.Cause, mediasource.ErrOrderUnavailable) {
		t.Errorf("Item(%s) = %v %v, outcome %+v; want its root preserved for a refused token", k, found, err, root.Outcome)
	}
	brec, _, _ := holderOf(t, s, epKey(t, 200, 1, 1))
	if queued := insts(nextWork(t, s, maxWorkLimit)); !slices.Equal(queued, []InstanceID{InstanceID(brec.Inst)}) {
		t.Errorf("the pass queued %v, want only series 2's %d, nothing under the preserved root", queued, brec.Inst)
	}
	ackAll(t, s)

	t.Run("an answered join clears the mark", func(t *testing.T) {
		passOver(t, s, "src", report{a, []mediasource.Item{e1}}, report{b, []mediasource.Item{f1}})
		if row, _ := rootStored(t, s, "src", &a); row.Preserved != 0 {
			t.Error("an answered join left the mark")
		}
	})
	t.Run("order_unknown clears the mark", func(t *testing.T) {
		passOver(t, s, "src", report{preservedOf(a), []mediasource.Item{unplaced(e1)}}, report{b, []mediasource.Item{f1}})
		unknown := unplaced(e1)
		unknown.Unidentified = mediasource.ReasonOrderUnknown
		passOver(t, s, "src", report{a, []mediasource.Item{unknown}}, report{b, []mediasource.Item{f1}})
		if row, _ := rootStored(t, s, "src", &a); row.Preserved != 0 {
			t.Error("an order_unknown read left the mark")
		}
		if h, found := getRow(t, s, s.t.holds, k); !found || h.Item != "1" {
			t.Errorf("the key an order_unknown read left: hold %+v found %v, want held for item 1", h, found)
		}
	})
	t.Run("retirement drops the mark with the root", func(t *testing.T) {
		passOver(t, s, "src", report{preservedOf(a), []mediasource.Item{unplaced(e1)}}, report{b, []mediasource.Item{f1}})
		passOver(t, s, "src", report{b, []mediasource.Item{f1}})
		if _, found := rootStored(t, s, "src", &a); found {
			t.Error("a root gone from its source kept its record")
		}
		if _, found := getRow(t, s, s.t.holds, k); found {
			t.Error("a root gone from its source kept its hold")
		}
	})
}

func TestPreservedBatchQueuesNothing(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "src")
	a := series("1", 100)
	e1 := episode("1", 1, 1, "/tv/a/s01e01.mkv")
	passOver(t, s, "src", report{a, []mediasource.Item{e1}})
	ackAll(t, s)
	moved := unplaced(e1)
	moved.VideoPath = "/tv/a/replaced.mkv"
	p := batchPass(t, s, "src", a)
	observe(t, s, "src", p, preservedOf(a), moved)
	finish(t, s, "src", p)
	if ws := nextWork(t, s, maxWorkLimit); len(ws) != 0 {
		t.Errorf("a preserved root's batch queued %v, want nothing", ws)
	}
	if _, inst, found := holderOf(t, s, epKey(t, 100, 1, 1)); !found || inst.VideoPath != e1.VideoPath {
		t.Errorf("holder = %v at %q, want the stored item at %q", found, inst.VideoPath, e1.VideoPath)
	}
}

// TestExcludedRootKeepsWhatIsStoredUnmarked: a preserved root whose join
// still fails once every item is excluded keeps its stored keys and
// sightings, takes the exclusion, and loses its mark and its condition.
func TestExcludedRootKeepsWhatIsStoredUnmarked(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "src")
	a := series("1", 100)
	e1 := episode("1", 1, 1, "/tv/a/s01e01.mkv")
	passOver(t, s, "src", report{a, []mediasource.Item{e1}})
	passOver(t, s, "src", report{preservedOf(a), []mediasource.Item{unplaced(e1)}})
	if sc, err := s.SourceConditions(t.Context(), "src"); err != nil || len(sc.Preserved) != 1 {
		t.Fatalf("SourceConditions = %+v, %v; want the preserved root", sc, err)
	}
	k := epKey(t, 100, 1, 1)
	_, inst0, _ := holderOf(t, s, k)
	sg0, _ := sightingOf(t, s, "src", a, "1")

	excluded := a
	excluded.Outcome = mediasource.Outcome{Excluded: true}
	moved, fresh := unplaced(e1), unplaced(episode("2", 1, 2, "/tv/a/s01e02.mkv"))
	moved.VideoPath, moved.Excluded, fresh.Excluded = "/tv/a/replaced.mkv", true, true
	passOver(t, s, "src", report{excluded, []mediasource.Item{moved, fresh}})

	if _, inst, found := holderOf(t, s, k); !found || inst.VideoPath != inst0.VideoPath {
		t.Errorf("holder of %s = %v at %q, want the stored item at %q", k, found, inst.VideoPath, inst0.VideoPath)
	}
	sg, _ := sightingOf(t, s, "src", a, "1")
	want := sg0
	want.Excluded = true
	if !sameRow(sightingCodec, &sg, &want) {
		t.Errorf("sighting %+v, want the stored one %+v, excluded", sg, want)
	}
	if _, found := sightingOf(t, s, "src", a, "2"); found {
		t.Error("a first-seen episode under an unjoined excluded root was written")
	}
	if row, _ := rootStored(t, s, "src", &a); row.Preserved != 0 || row.PreservedBy != 0 {
		t.Errorf("the excluded root kept its mark %d by %d", row.Preserved, row.PreservedBy)
	}
	if sc, err := s.SourceConditions(t.Context(), "src"); err != nil || len(sc.Preserved) != 0 {
		t.Errorf("SourceConditions = %+v, %v; want no preserved root", sc, err)
	}
	if _, root, found, err := s.Item(t.Context(), k); err != nil || !found || root.Outcome != (mediasource.Outcome{}) {
		t.Errorf("Item(%s) = %v %v, outcome %+v; want its root read", k, found, err, root.Outcome)
	}
}

// TestPreservedRootRefusesNewIntents: under a preserved root no Deliver,
// Retime, Delete or record move is admitted, writing nothing, while one admitted before
// the mark still settles.
func TestPreservedRootRefusesNewIntents(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	k, inst := showEpisode(t, s, "sonarr", epPath)
	deliver(t, s, pendingDeliver(t, inst, managedName, 1, k))
	beginDeliver(t, s, pendingDeliver(t, inst, "pending.en.srt", 2, k))
	p := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", p, preservedOf(show), unplaced(episode("e1", 1, 1, epPath)))
	finish(t, s, "sonarr", p)
	for name, call := range map[string]func() error{
		"a delivery": func() error {
			return s.BeginDeliver(t.Context(), videoOf(t, s, inst), pendingDeliver(t, inst, "a.en.srt", 3, k))
		},
		"a retime": func() error {
			return s.BeginRetime(t.Context(), videoOf(t, s, inst), recordAt(inst, managedName, enTag, 3), nil)
		},
		"a delete": func() error { return s.BeginDelete(t.Context(), videoOf(t, s, inst), inst, managedName, [32]byte{1}) },
		"a record move": func() error {
			return s.MoveRecord(t.Context(), videoOf(t, s, inst), inst, managedName, "S01E01.en.moved.srt", Identity{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			before, pending := headRev(t, s), pendingCount(t, s)
			if err := call(); !errors.Is(err, ErrRootPreserved) {
				t.Fatalf("Begin = %v, want ErrRootPreserved", err)
			}
			if headRev(t, s) != before || pendingCount(t, s) != pending {
				t.Error("a refusal wrote")
			}
		})
	}
	endDeliver(t, s, inst, "pending.en.srt", true)
	if pendingCount(t, s) != 0 {
		t.Error("the delivery admitted before the mark did not settle")
	}
}
