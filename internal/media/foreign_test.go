package media

import "testing"

// TestByID: an episode's id has one key, which is read back, and never that of a number.
func TestByID(t *testing.T) {
	ids := ExternalIDs{TVDB: 7}
	for id, want := range map[uint64]string{1: "tvdb-7-s32768e01", 9_123_456: "tvdb-7-s32907e13952", 1<<31 - 1: "tvdb-7-s65535e65535"} {
		n, ok := ByID(TVDB, id)
		k, chosen := Choose(Episode, ids, n)
		if !ok || !chosen || !n.Foreign() || k.String() != want {
			t.Errorf("%d has the key %s, %v; want %s", id, k, ok && chosen, want)
		}
		if back, err := ParseKey(k.String()); err != nil || back != k {
			t.Errorf("%s is read back as %s, %v", k, back, err)
		}
	}
	for _, id := range []uint64{0, 1 << 31} {
		if n, ok := ByID(TVDB, id); ok {
			t.Errorf("%d has the numbering %+v, want none", id, n)
		}
	}
	if _, ok := ByID(None, 1); ok || (Numbering{Scheme: TVDB, Season: 9999, Episode: 1}).Foreign() {
		t.Error("an id of no scheme has a key, or a season of 9999 counts as an id")
	}
}
