package statedb

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
)

// everyPage reads a list forward and then back, holding each page to its count,
// and answers the rows.
func everyPage[T any](t *testing.T, read func(From) (Page[T], error)) []T {
	t.Helper()
	var all []T
	var last Page[T]
	for from, more := (From{}), true; more; {
		p, err := read(from)
		if err != nil {
			t.Fatal(err)
		}
		if p.Offset != len(all) {
			t.Fatalf("a page after %d rows says %d", len(all), p.Offset)
		}
		all, last = append(all, p.Rows...), p
		from, more = p.Next()
	}
	if last.Total != len(all) {
		t.Fatalf("a list of %d rows says %d", len(all), last.Total)
	}
	steps := last.Offset
	for p := last; p.Offset > 0; steps-- {
		before, err := read(From{Place: p.First, Back: true})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(before.Rows); n == 0 || before.Offset >= p.Offset || before.Total != len(all) || !reflect.DeepEqual(before.Rows, all[before.Offset:before.Offset+n]) {
			t.Fatalf("the page before row %d starts at %d and holds %d of %d rows, or others than going forward", p.Offset, before.Offset, n, before.Total)
		}
		p = before
		if steps == 0 {
			t.Fatal("going back does not end")
		}
	}
	return all
}

// TestPageEdges reads five titles, two to a page.
func TestPageEdges(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	for n := range 5 {
		id := fmt.Sprint(n + 1)
		l.report("sonarr", series(id, uint64(n+1)), ep(id, 1, "/tv/"+id+".mkv"))
	}
	at := func(n uint64) string { return fmt.Sprintf(`["series %d","tvdb-%d"]`, n, n) }
	for what, c := range map[string]struct {
		from   From
		want   []string
		offset int
		more   bool
	}{
		"the first page":                          {From{}, []string{"tvdb-1", "tvdb-2"}, 0, true},
		"after the second":                        {From{Place: at(2)}, []string{"tvdb-3", "tvdb-4"}, 2, true},
		"after the fourth, the last page":         {From{Place: at(4)}, []string{"tvdb-5"}, 4, false},
		"after the last":                          {From{Place: at(5)}, []string{"tvdb-4", "tvdb-5"}, 3, false},
		"before the fifth":                        {From{Place: at(5), Back: true}, []string{"tvdb-3", "tvdb-4"}, 2, true},
		"before the second, a full first page":    {From{Place: at(2), Back: true}, []string{"tvdb-1", "tvdb-2"}, 0, true},
		"before the first, the first page":        {From{Place: at(1), Back: true}, []string{"tvdb-1", "tvdb-2"}, 0, true},
		"after a title that has gone, in between": {From{Place: at(22)}, []string{"tvdb-3", "tvdb-4"}, 2, true},
	} {
		t.Run(what, func(t *testing.T) {
			p, err := l.Roots(ctx, RootFilter{}, c.from, 2)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range p.Rows {
				got = append(got, r.Key.String())
			}
			if _, more := p.Next(); !slices.Equal(got, c.want) || p.Offset != c.offset || p.Total != 5 || more != c.more {
				t.Errorf("%q at %d of %d, more %v; want %q at %d of 5, more %v", got, p.Offset, p.Total, more, c.want, c.offset, c.more)
			}
		})
	}
	t.Run("a place that is none", func(t *testing.T) {
		if _, err := l.Roots(ctx, RootFilter{}, From{Place: "x"}, 2); err == nil {
			t.Error("the store answers a page at no place")
		}
	})
	t.Run("an empty list", func(t *testing.T) {
		p, err := l.Items(ctx, media.RootKey{}, From{}, 2)
		if _, more := p.Next(); err != nil || len(p.Rows) != 0 || p.Offset != 0 || p.Total != 0 || more {
			t.Errorf("nothing in it: %+v, more %v, %v", p, more, err)
		}
	})
}
