package statedb

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
)

// From is where a page of a list begins: after the row at Place, or, with Back,
// so that it ends before that row. The zero From is the first page, which also
// answers for one with too few rows before it, as the last page does for one
// with no row after it.
type From struct {
	Place string // a Page's First or Last
	Back  bool
}

// Page is a part of a list: Rows, after the Offset rows before them, of Total.
// First and Last are the places of its end rows. All of it is read at once.
type Page[T any] struct {
	First, Last string
	Rows        []T
	Offset      int
	Total       int
}

// Next is where the page after p begins; false when p is the last.
func (p *Page[T]) Next() (From, bool) {
	return From{Place: p.Last}, len(p.Rows) > 0 && p.Offset+len(p.Rows) < p.Total
}

// maxListLimit bounds every page of a list.
const maxListLimit = 500

// list is a query a page is read from. A row's place is a JSON array of the
// columns in order, which no two rows share.
type list struct {
	from  string // what follows from, its conditions included
	order []string
	args  []any
	desc  bool
}

// pageOf reads the page of l at from, its rows by read in the order of places.
func pageOf[T any](ctx context.Context, s *Store, l *list, from From, limit int, read func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]T, error)) (p Page[T], err error) {
	if limit < 1 || limit > maxListLimit {
		return p, errtext.Errorf("the list limit %d is outside 1 to %d", limit, maxListLimit)
	}
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		var e error
		if p.Total, e = l.count(ctx, tx, "", ""); e != nil {
			return e
		}
		places, e := l.places(ctx, tx, from, limit)
		if e != nil {
			return e
		}
		if len(places) == 0 {
			return nil
		}
		p.First, p.Last = places[0], places[len(places)-1]
		if p.Offset, e = l.count(ctx, tx, l.before(), p.First); e != nil {
			return e
		}
		p.Rows, e = read(ctx, tx, places)
		return e
	})
	if err != nil {
		return Page[T]{}, err
	}
	return p, nil
}

// places are the places of the page at from, in the list's order.
func (l *list) places(ctx context.Context, tx *sqlitestore.Tx, from From, limit int) ([]string, error) {
	if !from.Back {
		out, err := l.run(ctx, tx, l.after(), from.Place, l.desc, limit)
		if err != nil || len(out) > 0 || from.Place == "" {
			return out, err
		}
		out, err = l.run(ctx, tx, "", "", !l.desc, limit) // the rest has gone: the last page
		slices.Reverse(out)
		return out, err
	}
	out, err := l.run(ctx, tx, l.before(), from.Place, !l.desc, limit)
	if err != nil || len(out) == limit {
		slices.Reverse(out)
		return out, err
	}
	return l.run(ctx, tx, "", "", l.desc, limit) // fewer come before: the first page
}

func (l *list) before() string {
	if l.desc {
		return ">"
	}
	return "<"
}

func (l *list) after() string {
	if l.desc {
		return "<"
	}
	return ">"
}

func (l *list) run(ctx context.Context, tx *sqlitestore.Tx, side, place string, desc bool, limit int) ([]string, error) {
	where, args := l.beside(side, place)
	order := strings.Join(l.order, ", ")
	if desc {
		order = strings.Join(l.order, " desc, ") + " desc"
	}
	return sqlitestore.All(ctx, tx, scanText, "select json_array("+strings.Join(l.order, ", ")+") from "+l.from+where+" order by "+order+" limit ?", append(args, limit)...)
}

func (l *list) count(ctx context.Context, tx *sqlitestore.Tx, side, place string) (int, error) {
	where, args := l.beside(side, place)
	n, _, err := sqlitestore.One(ctx, tx, scanInt, "select count(*) from "+l.from+where, args...)
	return int(n), err
}

// beside narrows l to the rows on side of place, "" for all.
func (l *list) beside(side, place string) (where string, args []any) {
	args = slices.Clone(l.args)
	if side == "" || place == "" {
		return "", args
	}
	parts := make([]string, len(l.order))
	for i := range parts {
		parts[i] = fmt.Sprintf("json_extract(?, '$[%d]')", i)
		args = append(args, place)
	}
	return " and (" + strings.Join(l.order, ", ") + ") " + side + " (" + strings.Join(parts, ", ") + ")", args
}

// eachPlace reads one row for each of places; P is an array of the columns.
func eachPlace[P, T any](places []string, read func(P) (T, error)) ([]T, error) {
	out := make([]T, 0, len(places))
	for _, place := range places {
		at, err := cells[P](place)
		if err != nil {
			return nil, err
		}
		row, err := read(at)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

func cells[P any](place string) (at P, err error) {
	if err = json.Unmarshal([]byte(place), &at); err != nil {
		return at, corrupt("a place in a list", err)
	}
	return at, nil
}
