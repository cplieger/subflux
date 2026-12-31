package statedb

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
)

// TestSize fills a store as large as a large home's and says how long each thing
// takes: STORE_SIZE=1 go test -run TestSize -v.
func TestSize(t *testing.T) {
	if os.Getenv("STORE_SIZE") == "" {
		t.Skip("STORE_SIZE is not set")
	}
	l := newLibrary(t, "sonarr")
	timed := func(what string, do func()) {
		start := time.Now()
		do()
		t.Logf("%-50s %v", what, time.Since(start).Round(100*time.Microsecond))
	}
	root := func(n int) (mediasource.Root, []mediasource.Item) {
		r := series(fmt.Sprintf("s%d", n), uint64(1000+n))
		var items []mediasource.Item
		for e := range 13 {
			items = append(items, ep(fmt.Sprintf("%d-%d", n, e), e+1, fmt.Sprintf("/tv/Series %d/Season 01/Series.%d.S01E%02d.1080p.WEB-DL.x264-GRP.mkv", n, n, e+1)))
		}
		return r, items
	}
	policy := policyOf(t, "en", "fr")
	l.rulesOf(policy)

	pass := func() {
		read := l.BeginRead("sonarr", Scope{})
		for n := range 5570 {
			r, items := root(n)
			if _, err := read.Report(t.Context(), &r, items); err != nil {
				t.Fatal(err)
			}
		}
		if err := read.End(t.Context(), End{Whole: true}); err != nil {
			t.Fatal(err)
		}
	}
	timed("first read: 5,570 titles, 72,410 entries", pass)
	timed("the same read again", pass)
	l.exec("insert into looks(video, folder_at, probed_at, tracks) select id, 1, 1, '[]' from videos")
	l.exec("insert into beside(video, name, language, flags, size, modified) select id, 'x.en.srt', 'en', 0, 0, 0 from videos where id % 3 > 0")
	timed("a page of 50 titles", func() { _, err := l.Roots(t.Context(), RootFilter{}, From{}, 50); l.must(err) })
	timed("the titles that lack French, most first", func() {
		_, err := l.Roots(t.Context(), RootFilter{Standing: StandsMissing, Target: tag("fr"), ByMissing: true, Down: true}, From{}, 50)
		l.must(err)
	})
	timed("the counts for one word", func() { _, err := l.CountRoots(t.Context(), RootFilter{Find: []string{"7"}}); l.must(err) })
	timed("a series of 13", func() { _, err := l.Items(t.Context(), key(t, "tvdb-2000", 1).Root(), From{}, 50); l.must(err) })
	timed("what is not placed", func() { _, err := l.Unidentified(t.Context(), From{}, 50); l.must(err) })
	timed("next in line", func() { _, err := l.NextWork(t.Context(), 100); l.must(err) })
	timed("other rules: every title counted anew", func() { l.recount(policyOf(t, "fr", "en")) })
}
