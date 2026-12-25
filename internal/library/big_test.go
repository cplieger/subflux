package library

import (
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/invented"
)

// TestALargeLibrary says how long the common work takes with 5,000 films.
func TestALargeLibrary(t *testing.T) {
	if testing.Short() {
		t.Skip("it makes 5,000 folders")
	}
	films := make([]invented.Film, 5000)
	for i := range films {
		films[i] = made(i+1, fmt.Sprintf("Film %d", i))
	}
	h := newHouse(t, films...)
	for i := range films {
		h.write(fmt.Sprintf("Film %d/Film %d.fr.srt", i, i), "un")
	}
	for _, step := range []struct {
		name string
		do   func()
		most time.Duration
	}{
		{"the first reading, with a look at each folder and video", func() { h.read() }, 2 * time.Minute},
		{"a second reading", func() { h.read() }, 20 * time.Second},
		{"what is missing everywhere", func() { h.each(func(*Video) {}) }, 5 * time.Second},
	} {
		began := time.Now()
		step.do()
		took := time.Since(began)
		t.Logf("%s: %v", step.name, took.Round(time.Millisecond))
		if took > step.most {
			t.Errorf("%s took %v", step.name, took)
		}
	}
}
