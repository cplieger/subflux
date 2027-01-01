package media

import "testing"

// TestInOrder: an episode of each other order has a key of its own beside that of the
// scheme's own list, and a number no key can hold has none.
func TestInOrder(t *testing.T) {
	ids, at := ExternalIDs{TVDB: 7}, Numbering{Scheme: TVDB, Season: 1, Episode: 2}
	keys := map[Key]string{}
	add := func(order string, n Numbering) {
		k, ok := Choose(Episode, ids, n)
		if other, taken := keys[k]; !ok || taken {
			t.Errorf("%q has the key %s, chosen %v, as %q has", order, k, ok, other)
		}
		if back, err := ParseKey(k.String()); err != nil || back != k {
			t.Errorf("%s is read back as %s, %v", k, back, err)
		}
		keys[k] = order
	}
	add("", at)
	for _, order := range orders {
		n, ok := at.InOrder(order)
		if !ok || !n.Foreign() {
			t.Errorf("%q gives %+v, %v, want a number of its own", order, n, ok)
		}
		add(order, n)
	}
	if at.Foreign() {
		t.Error("a number of the scheme's own list counts as another order's")
	}
	for _, c := range []struct {
		order  string
		season int
	}{{"official", 1}, {"", 1}, {"dvd", OrderStep}, {"alttwo", 5536}} {
		if n, ok := (Numbering{Scheme: TVDB, Season: c.season, Episode: 1}).InOrder(c.order); ok {
			t.Errorf("season %d of %q has the number %+v, want none", c.season, c.order, n)
		}
	}
}
