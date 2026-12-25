package statedb

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func rawCursor(t *testing.T, c ListCursor) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(string(c))
	if err != nil || len(b) == 0 {
		t.Fatalf("cursor %q: %v", c, err)
	}
	return b
}

func cursorOfBytes(b []byte) ListCursor {
	return ListCursor(base64.RawURLEncoding.EncodeToString(b))
}

func TestCursorInvalidCases(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	passOver(t, s, "sonarr",
		report{series("1", 100), []mediasource.Item{episode("11", 1, 1, "/tv/100/E01.mkv"), episode("12", 1, 2, "/tv/100/E02.mkv")}},
		report{series("2", 200), []mediasource.Item{episode("21", 1, 1, "/tv/200/E01.mkv")}},
		report{series("3", 0), []mediasource.Item{episode("31", 1, 1, "/tv/x/E01.mkv"), episode("32", 1, 2, "/tv/x/E02.mkv")}},
	)
	k1, k2, k3 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 2), epKey(t, 200, 1, 1)
	recordAttempts(t, s, attemptOf(1, false, k1), attemptOf(1, false, k1), attemptOf(1, false, k3))
	r1, r2 := k1.Root(), k3.Root()

	roots, items, unidentified := cursorLists(t, s, r1)
	itemHist, rootHist, wholeLog := historyCursors(t, s, k1)

	rootsPage := func(c ListCursor) error { _, _, err := s.Roots(t.Context(), c, 1); return err }
	itemsPage := func(r media.RootKey) func(ListCursor) error {
		return func(c ListCursor) error { _, _, err := s.Items(t.Context(), r, c, 1); return err }
	}
	unidentifiedPage := func(c ListCursor) error { _, _, err := s.Unidentified(t.Context(), c, 1); return err }
	historyPage := func(h HistoryScope) func(ListCursor) error {
		return func(c ListCursor) error { _, _, err := s.History(t.Context(), h, c, 1); return err }
	}
	edit := func(c ListCursor, f func([]byte) []byte) ListCursor { return cursorOfBytes(f(rawCursor(t, c))) }

	cases := []struct {
		page   func(ListCursor) error
		name   string
		cursor ListCursor
	}{
		{rootsPage, "bad encoding", "!!"},
		{rootsPage, "padded encoding", roots + "=="},
		{rootsPage, "root key one byte short", edit(roots, func(b []byte) []byte { return b[:len(b)-1] })},
		{rootsPage, "kind alone", edit(roots, func(b []byte) []byte { return b[:1] })},
		{itemsPage(r1), "item key one byte long", edit(items, func(b []byte) []byte { return append(b, 0) })},
		{rootsPage, "unknown list kind", edit(roots, func(b []byte) []byte { b[0] = 9; return b })},
		{rootsPage, "a root key no key text spells", edit(roots, func(b []byte) []byte { return append(b[:1], make([]byte, 10)...) })},
		{unidentifiedPage, "a sighting key that does not decode", edit(unidentified, func(b []byte) []byte { return append(b[:1], 0xff) })},
		{itemsPage(r1), "roots cursor given to Items", roots},
		{rootsPage, "items cursor given to Roots", items},
		{historyPage(ItemHistory(k1)), "unidentified cursor given to History", unidentified},
		{itemsPage(r2), "items cursor of another root", items},
		{historyPage(ItemHistory(k2)), "item history cursor of another item", itemHist},
		{historyPage(ItemHistory(k1)), "root history cursor given to item history", rootHist},
		{historyPage(RootHistory(r1)), "whole-log cursor given to root history", wholeLog},
		{historyPage(HistoryScope{}), "item history cursor given to the whole log", itemHist},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.page(tc.cursor); !errors.Is(err, ErrCursorInvalid) {
				t.Errorf("err = %v, want ErrCursorInvalid", err)
			}
		})
	}
	t.Run("each cursor pages its own list", func(t *testing.T) {
		for _, err := range []error{
			rootsPage(roots), itemsPage(r1)(items), unidentifiedPage(unidentified),
			historyPage(ItemHistory(k1))(itemHist), historyPage(RootHistory(r1))(rootHist), historyPage(HistoryScope{})(wholeLog),
		} {
			if err != nil {
				t.Error(err)
			}
		}
	})
}

// cursorLists answers the first page's cursor of Roots, Items(r) and
// Unidentified at limit 1.
func cursorLists(t *testing.T, s *Store, r media.RootKey) (roots, items, unidentified ListCursor) {
	t.Helper()
	var err error
	if _, roots, err = s.Roots(t.Context(), "", 1); err != nil || roots == "" {
		t.Fatalf("Roots: %q, %v", roots, err)
	}
	if _, items, err = s.Items(t.Context(), r, "", 1); err != nil || items == "" {
		t.Fatalf("Items: %q, %v", items, err)
	}
	if _, unidentified, err = s.Unidentified(t.Context(), "", 1); err != nil || unidentified == "" {
		t.Fatalf("Unidentified: %q, %v", unidentified, err)
	}
	return roots, items, unidentified
}

func historyCursors(t *testing.T, s *Store, k media.Key) (item, root, whole ListCursor) {
	t.Helper()
	cursor := func(h HistoryScope) ListCursor {
		_, c := history(t, s, h, "", 1)
		if c == "" {
			t.Fatal("a one-row history page answered the last page")
		}
		return c
	}
	return cursor(ItemHistory(k)), cursor(RootHistory(k.Root())), cursor(HistoryScope{})
}

func TestCursorAfterDeletePositions(t *testing.T) {
	t.Parallel()
	t.Run("Items", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		r := series("1", 100)
		var eps []mediasource.Item
		for e := 1; e <= 5; e++ {
			eps = append(eps, episode(fmt.Sprint(e), 1, e, fmt.Sprintf("/tv/S/E%02d.mkv", e)))
		}
		passOver(t, s, "sonarr", report{r, eps})
		root := epKey(t, 100, 1, 1).Root()
		page, c, err := s.Items(t.Context(), root, "", 2)
		if err != nil || len(page) != 2 {
			t.Fatalf("first page %v, %v", itemKeys(page), err)
		}
		passOver(t, s, "sonarr", report{r, slices.Delete(slices.Clone(eps), 1, 2)})
		page, _, err = s.Items(t.Context(), root, c, 2)
		if want := []media.Key{epKey(t, 100, 1, 3), epKey(t, 100, 1, 4)}; err != nil || !slices.Equal(itemKeys(page), want) {
			t.Errorf("after S01E02 retired: %v, %v; want %v", itemKeys(page), err, want)
		}
	})
	t.Run("Roots", func(t *testing.T) {
		s, _ := newLibrary(t, "radarr")
		var rs []report
		for _, id := range []string{"1", "2", "3"} {
			rs = append(rs, report{movie(id, uint64(id[0]-'0')), []mediasource.Item{film(id, "/m/"+id+".mkv")}})
		}
		passOver(t, s, "radarr", rs...)
		_, c, err := s.Roots(t.Context(), "", 1)
		if err != nil {
			t.Fatal(err)
		}
		passOver(t, s, "radarr", rs[1:]...)
		page, _, err := s.Roots(t.Context(), c, 1)
		if err != nil || len(page) != 1 || page[0].Key != movieKey(t, 2).Root() {
			t.Errorf("after tmdb-1 retired: %+v, %v; want tmdb-2", page, err)
		}
	})
	t.Run("Unidentified", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		r := series("5", 0)
		eps := []mediasource.Item{episode("51", 1, 1, "/tv/x/E01.mkv"), episode("52", 1, 2, "/tv/x/E02.mkv"), episode("53", 1, 3, "/tv/x/E03.mkv")}
		passOver(t, s, "sonarr", report{r, eps})
		_, c, err := s.Unidentified(t.Context(), "", 1)
		if err != nil {
			t.Fatal(err)
		}
		passOver(t, s, "sonarr", report{r, eps[1:]})
		page, _, err := s.Unidentified(t.Context(), c, 1)
		if err != nil || len(page) != 1 || page[0].Item.Native != "52" {
			t.Errorf("after 51 retired: %+v, %v; want 52", page, err)
		}
	})
}

// listPage reads one page of a list at limit from c.
type listPage[T any] func(c ListCursor, limit int) ([]T, ListCursor, error)

// pagedAcross reads the first page of read at limit 2, runs change, then
// walks the rest of the list from the first page's cursor to the empty
// cursor, failing on one that does not advance, and checks both against
// want, the rows' keys as key spells them. change must remove
// deleted, a row of the first page, which a read of the whole list after it
// must not hold.
func pagedAcross[T any](t *testing.T, read listPage[T], key func(*T) string, change func(), deleted string, wantFirst, wantRest []string) {
	t.Helper()
	const limit = 2
	keys := func(rows []T) []string {
		out := make([]string, 0, len(rows))
		for i := range rows {
			out = append(out, key(&rows[i]))
		}
		return out
	}
	walk := func(c ListCursor) []string {
		var rows []T
		for range 100 {
			page, next, err := read(c, limit)
			if err != nil {
				t.Fatalf("page after %q: %v", c, err)
			}
			rows = append(rows, page...)
			if next == "" {
				return keys(rows)
			}
			if next == c {
				t.Fatalf("page after %q answered its own cursor", c)
			}
			c = next
		}
		t.Fatalf("100 pages did not reach the empty cursor")
		return nil
	}
	first, c, err := read("", limit)
	if err != nil || c == "" {
		t.Fatalf("first page: cursor %q, %v", c, err)
	}
	if got := keys(first); !slices.Equal(got, wantFirst) || !slices.Contains(got, deleted) {
		t.Errorf("first page %v, want %v holding %s", got, wantFirst, deleted)
	}
	change()
	if got := walk(c); !slices.Equal(got, wantRest) {
		t.Errorf("pages after the change %v, want %v", got, wantRest)
	}
	if all := walk(""); slices.Contains(all, deleted) {
		t.Errorf("the whole list after the change %v still holds %s", all, deleted)
	}
}

// plantOldest stores d under sequence 0, below every appended download, as
// no statedb write does: it stands for a row that sorts after a history
// cursor.
func plantOldest(t *testing.T, s *Store, d Download) {
	t.Helper()
	row, err := downloadRowOf(&d)
	if err != nil {
		t.Fatal(err)
	}
	update(t, s, func(tx *bolttable.Tx) error { return s.t.downloads.Put(tx, 0, &row) })
}

// TestPagingAcrossChanges inserts two rows before a first page's cursor and
// one after it and removes a row that page returned, so the rows before the
// cursor grow by one and a position counted in rows would repeat one: the
// pages after it list each row still present past the cursor once, in list
// order, the row inserted after the cursor included and nothing of the first
// page again.
func TestPagingAcrossChanges(t *testing.T) {
	t.Parallel()
	t.Run("Roots", func(t *testing.T) {
		s, _ := newLibrary(t, "radarr")
		films := func(ids ...int) []report {
			rs := make([]report, 0, len(ids))
			for _, id := range ids {
				n := strconv.Itoa(id)
				rs = append(rs, report{movie(n, uint64(id)), []mediasource.Item{film(n, "/m/"+n+".mkv")}})
			}
			return rs
		}
		passOver(t, s, "radarr", films(10, 20, 30, 40, 50)...)
		root := func(id int) string { return movieKey(t, id).Root().String() }
		pagedAcross(t,
			func(c ListCursor, n int) ([]RootRow, ListCursor, error) { return s.Roots(t.Context(), c, n) },
			func(r *RootRow) string { return r.Key.String() },
			func() { passOver(t, s, "radarr", films(5, 15, 20, 30, 35, 40, 50)...) },
			root(10), []string{root(10), root(20)}, []string{root(30), root(35), root(40), root(50)})
	})
	t.Run("Items", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		r := series("1", 100)
		eps := func(ns ...int) report {
			items := make([]mediasource.Item, 0, len(ns))
			for _, e := range ns {
				items = append(items, episode(strconv.Itoa(e), 1, e, fmt.Sprintf("/tv/S/E%02d.mkv", e)))
			}
			return report{r, items}
		}
		passOver(t, s, "sonarr", eps(2, 4, 6, 8, 10))
		ep := func(e int) string { return epKey(t, 100, 1, e).String() }
		pagedAcross(t,
			func(c ListCursor, n int) ([]ItemRow, ListCursor, error) {
				return s.Items(t.Context(), epKey(t, 100, 1, 2).Root(), c, n)
			},
			func(row *ItemRow) string { return row.Key.String() },
			func() { passOver(t, s, "sonarr", eps(1, 3, 4, 5, 6, 8, 10)) },
			ep(2), []string{ep(2), ep(4)}, []string{ep(5), ep(6), ep(8), ep(10)})
	})
	t.Run("Unidentified", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		r := series("5", 0)
		eps := func(ns ...int) report {
			items := make([]mediasource.Item, 0, len(ns))
			for _, e := range ns {
				items = append(items, episode(strconv.Itoa(e), 1, e, fmt.Sprintf("/tv/x/E%02d.mkv", e)))
			}
			return report{r, items}
		}
		passOver(t, s, "sonarr", eps(52, 54, 56, 58, 60))
		pagedAcross(t,
			func(c ListCursor, n int) ([]UnidentifiedRow, ListCursor, error) {
				return s.Unidentified(t.Context(), c, n)
			},
			func(u *UnidentifiedRow) string { return string(u.Item.Native) },
			func() { passOver(t, s, "sonarr", eps(51, 53, 54, 55, 56, 58, 60)) },
			"52", []string{"52", "54"}, []string{"55", "56", "58", "60"})
	})
	for _, sc := range []struct {
		scope func(media.Key) HistoryScope
		name  string
	}{
		{ItemHistory, "History of an item"},
		{func(k media.Key) HistoryScope { return RootHistory(k.Root()) }, "History of a root"},
		{func(media.Key) HistoryScope { return HistoryScope{} }, "History of the whole log"},
	} {
		t.Run(sc.name, func(t *testing.T) {
			s, _ := newLibrary(t, "radarr")
			k := movieKey(t, 7)
			attempt := func(n int) Download {
				d := attemptOf(1, false, k)
				d.Attempt = n
				return d
			}
			for n := 1; n <= 5; n++ {
				recordAttempts(t, s, attempt(n))
			}
			pagedAcross(t,
				func(c ListCursor, n int) ([]Download, ListCursor, error) {
					return s.History(t.Context(), sc.scope(k), c, n)
				},
				func(d *Download) string { return strconv.Itoa(d.Attempt) },
				func() {
					recordAttempts(t, s, attempt(6), attempt(7))
					plantOldest(t, s, attempt(0))
					deleteAttempt(t, s, k, 5)
				},
				"5", []string{"5", "4"}, []string{"3", "2", "1", "0"})
		})
	}
}
