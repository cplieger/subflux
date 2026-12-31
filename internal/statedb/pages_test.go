package statedb

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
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

// TestPagesWhileTheListChanges: reading on after a page skips nothing and repeats nothing,
// also when the row it ended at has gone meanwhile and another has come before it.
func TestPagesWhileTheListChanges(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	long := series("long", 100)
	episodes := func(numbers ...int) {
		var items []mediasource.Item
		for _, n := range numbers {
			items = append(items, ep(fmt.Sprint(n), n, ""))
		}
		l.report("sonarr", long, items...)
	}
	episodes(1, 2, 3, 4, 5)
	for n := range 5 {
		id := fmt.Sprint(n + 1)
		l.report("sonarr", series(id, uint64(n+1)))
		l.report("sonarr", series("lost"+id, 0), ep("e"+id, 1, "/tv/lost"+id+".mkv"))
		l.tried(n+1, key(t, "tvdb-1", 1))
	}
	for what, c := range map[string]struct {
		read   func(From) (names []string, next From, more bool, err error)
		change func()
		want   []string
	}{
		"titles": {func(f From) ([]string, From, bool, error) {
			p, err := l.Roots(ctx, RootFilter{}, f, 2)
			next, more := p.Next()
			return namesOfRows(p.Rows, func(r RootRow) string { return r.Key.String() }), next, more, err
		}, func() { l.gone(series("2", 2)); l.report("sonarr", series("0", 90)) }, []string{"tvdb-1", "tvdb-2", "tvdb-3", "tvdb-4", "tvdb-5", "tvdb-100"}},
		"episodes": {func(f From) ([]string, From, bool, error) {
			p, err := l.Items(ctx, key(t, "tvdb-100", 1).Root(), f, 2)
			next, more := p.Next()
			return namesOfRows(p.Rows, func(r ItemRow) string { return string(r.Item.Native) }), next, more, err
		}, func() { episodes(0, 1, 3, 4, 5) }, []string{"1", "2", "3", "4", "5"}},
		"those with no place": {func(f From) ([]string, From, bool, error) {
			p, err := l.Unidentified(ctx, f, 2)
			next, more := p.Next()
			return namesOfRows(p.Rows, func(r UnidentifiedRow) string { return string(r.Item.Native) }), next, more, err
		}, func() {
			l.gone(series("lost2", 0))
			l.report("sonarr", series("lost3", 0), ep("e3", 1, "/tv/lost3.mkv"))
		}, []string{"e1", "e2", "e3", "e4", "e5"}},
		"history": {func(f From) ([]string, From, bool, error) {
			p, err := l.History(ctx, HistoryFilter{}, f, 2)
			next, more := p.Next()
			return namesOfRows(p.Rows, func(d Download) string { return fmt.Sprint(d.Attempt) }), next, more, err
		}, func() { l.tried(6, key(t, "tvdb-1", 1)); l.exec("delete from history where id = 4") }, []string{"5", "4", "3", "2", "1"}},
	} {
		t.Run(what, func(t *testing.T) {
			var got []string
			for from, more, page := (From{}), true, 0; more; page++ {
				var names []string
				var err error
				if names, from, more, err = c.read(from); err != nil {
					t.Fatal(err)
				}
				if got = append(got, names...); page == 0 {
					c.change()
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("read %q, want %q", got, c.want)
			}
		})
	}
}

func namesOfRows[T any](rows []T, name func(T) string) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = name(rows[i])
	}
	return out
}
