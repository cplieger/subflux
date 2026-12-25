package store

import (
	"fmt"
	"testing"
	"time"
)

// A library of the size of a large home: 4,000 films, 1,500 series with 50
// episodes each.
func TestALargeLibraryIsReadQuickly(t *testing.T) {
	if testing.Short() {
		t.Skip("takes seconds")
	}
	s := newStore(t)
	var list []Title
	for i := range 4000 {
		list = append(list, film(fmt.Sprint(i), uint64(i+1), fmt.Sprintf("/m/%d", i)))
	}
	for i := range 1500 {
		var episodes []string
		for e := range 50 {
			episodes = append(episodes, fmt.Sprintf("%dx%d=%d:%d.mkv", e/10+1, e%10+1, i*100+e+1, e))
		}
		list = append(list, series(fmt.Sprint("s", i), uint64(i+1), fmt.Sprintf("/tv/%d", i), episodes...))
	}
	began := time.Now()
	take(t, s, "one", list...)
	first := time.Since(began)
	began = time.Now()
	if got := take(t, s, "one", list...); got.Written+got.Gone+got.Moved != 0 {
		t.Errorf("%+v, want nothing", got)
	}
	again := time.Since(began)
	t.Logf("first %v, the same again %v", first, again)
	if again > 10*time.Second {
		t.Errorf("the same again took %v", again)
	}
}
