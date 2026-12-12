package seriesorder

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"

	"github.com/cplieger/subflux/internal/mediasource"
)

type place struct{ season, episode int }

// listing is a JoinQuery prepared for agrees' checks.
type listing struct {
	q    *mediasource.JoinQuery
	lang string // the title language the source's titles are in
	hash [32]byte
}

func newListing(q *mediasource.JoinQuery) listing {
	return listing{q: q, lang: metadataCode(q.Language), hash: listHash(q)}
}

// listHash is the list fact's key: the series, its order, its language and
// every listed episode, each string length-prefixed so no two lists collide.
func listHash(q *mediasource.JoinQuery) [32]byte {
	h := sha256.New()
	var b []byte
	str := func(s string) { b = binary.AppendUvarint(b, uint64(len(s))); b = append(b, s...) }
	num := func(n int) { b = binary.AppendVarint(b, int64(n)) }
	b = binary.AppendUvarint(b, q.ID)
	str(q.Order.ID)
	str(q.Order.Label)
	str(q.Order.Catalogue)
	if q.Order.KeyOrder {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	str(q.Language.String())
	for _, e := range q.Episodes {
		num(e.Season)
		num(e.Episode)
		num(e.Absolute)
		str(e.AirDate)
		str(e.Title)
		b = binary.AppendUvarint(b, e.ID)
	}
	h.Write(b)
	return [32]byte(h.Sum(nil))
}

// readingIndex is one reading's entries at each place of the listing's order.
type readingIndex struct {
	r       *mediasource.SeriesEvidence
	titles  *mediasource.TitleSet // nil: the reading holds none in the listing's language
	aired   map[place][]int       // indexes into Catalogue.Episodes
	extra   map[place][]string    // the air dates of Extra entries
	byID    map[uint64]int        // indexes into Catalogue.Episodes
	noDates bool
	known   bool // the reading holds the listing's order
}

func (l *listing) index(r *mediasource.SeriesEvidence) readingIndex {
	c := &r.Catalogue
	ix := readingIndex{r: r, aired: map[place][]int{}, extra: map[place][]string{}, byID: episodeIDs(c), noDates: true}
	if i := slices.IndexFunc(r.Titles, func(t mediasource.TitleSet) bool { return t.Language == l.lang }); i >= 0 {
		ix.titles = &r.Titles[i]
	}
	for _, e := range c.Episodes {
		ix.noDates = ix.noDates && e.AirDate == ""
	}
	for _, o := range c.Orders {
		for _, x := range o.Extra {
			ix.noDates = ix.noDates && x.AirDate == ""
		}
	}
	if l.q.Order.KeyOrder {
		ix.known = true
		for i, e := range c.Episodes {
			p := place{e.Season, e.Episode}
			ix.aired[p] = append(ix.aired[p], i)
		}
		return ix
	}
	o := slices.IndexFunc(c.Orders, func(o mediasource.CatalogueOrder) bool { return o.ID == l.q.Order.Catalogue })
	if o < 0 {
		return ix
	}
	ix.known = true
	for i, p := range c.Orders[o].Places {
		if p.Listed {
			k := place{p.Season, p.Episode}
			ix.aired[k] = append(ix.aired[k], i)
		}
	}
	for _, x := range c.Orders[o].Extra {
		k := place{x.Season, x.Episode}
		ix.extra[k] = append(ix.extra[k], x.AirDate)
	}
	return ix
}

// at is the aired entries at e's place: same, the one with e's id, -1 when
// none or e has none; rest, the others unless e's id conflicts with theirs.
func (ix *readingIndex) at(e *mediasource.Listed) (same int, rest []int) {
	same = -1
	for _, i := range ix.aired[place{e.Season, e.Episode}] {
		switch id := ix.r.Catalogue.Episodes[i].ID; {
		case e.ID != 0 && id == e.ID:
			same = i
		case e.ID == 0 || id == 0:
			rest = append(rest, i)
		}
	}
	return same, rest
}

func episodeIDs(c *mediasource.Catalogue) map[uint64]int {
	out := make(map[uint64]int, len(c.Episodes))
	for i, e := range c.Episodes {
		out[e.ID] = i
	}
	return out
}

// free reports whether the reading holds e's id and nothing at e's place.
func (ix *readingIndex) free(e *mediasource.Listed) bool {
	p := place{e.Season, e.Episode}
	_, held := ix.byID[e.ID]
	return held && e.ID != 0 && len(ix.aired[p]) == 0 && len(ix.extra[p]) == 0
}

func (ix *readingIndex) dateOK(listed, held string) bool { return ix.noDates || listed == held }

// titleOK is check 3: the title set holds the listed title, or none while
// the source lists no title.
func (ix *readingIndex) titleOK(id uint64, listed string) bool {
	ts := ix.titles.Titles
	i, found := slices.BinarySearchFunc(ts, id, func(t mediasource.EpisodeTitle, id uint64) int {
		switch {
		case t.ID < id:
			return -1
		case t.ID > id:
			return 1
		}
		return 0
	})
	if found {
		return ts[i].Title == listed
	}
	return listed == ""
}

// agrees is the three agreement checks for one listed episode. One whose
// id the reading holds at its place agrees when its air date matches; one
// under another order at a place the reading leaves empty agrees by its id
// and its air date, or by its id alone when it lists none. An aired entry
// there with another positive id is no place, date and title match, though
// an Extra at the place can still agree by air date.
func (ix *readingIndex) agrees(l *listing, e *mediasource.Listed) bool {
	if !ix.known {
		return false
	}
	same, rest := ix.at(e)
	if same >= 0 {
		return ix.dateOK(e.AirDate, ix.r.Catalogue.Episodes[same].AirDate)
	}
	if !l.q.Order.KeyOrder && ix.free(e) {
		return e.AirDate == "" || ix.dateOK(e.AirDate, ix.r.Catalogue.Episodes[ix.byID[e.ID]].AirDate)
	}
	if !l.q.Order.KeyOrder && ix.titles == nil {
		return false
	}
	for _, i := range rest {
		ep := &ix.r.Catalogue.Episodes[i]
		if ix.dateOK(e.AirDate, ep.AirDate) && (l.q.Order.KeyOrder || ix.titleOK(ep.ID, e.Title)) {
			return true
		}
	}
	return slices.ContainsFunc(ix.extra[place{e.Season, e.Episode}], func(date string) bool { return ix.dateOK(e.AirDate, date) })
}

// disagreeing counts the listed episodes the reading does not agree with;
// with no reading, every one.
func (l *listing) disagreeing(r *mediasource.SeriesEvidence) int {
	if r == nil {
		return len(l.q.Episodes)
	}
	ix := l.index(r)
	return l.against(&ix)
}

func (l *listing) against(ix *readingIndex) int {
	n := 0
	for i := range l.q.Episodes {
		if !ix.agrees(l, &l.q.Episodes[i]) {
			n++
		}
	}
	return n
}

// agrees reports whether r holds the list's order and agrees with every
// listed episode, so a list of no episodes agrees only with a reading
// holding its order.
func (l *listing) agrees(r *mediasource.SeriesEvidence) bool {
	ix := l.index(r)
	return ix.known && l.against(&ix) == 0
}

// agreesWithAny reports whether the list agrees with one of rs.
func (l *listing) agreesWithAny(rs []mediasource.SeriesEvidence) bool {
	for i := range rs {
		if l.agrees(&rs[i]) {
			return true
		}
	}
	return false
}

// joined answers each listed episode from r, which it agrees with: under the
// aired order its own place, else the aired episode at its place with its
// id, else the one aired episode at its place, else, at a place only Extra
// entries hold or none, the aired episode with its id; OK false otherwise.
func (l *listing) joined(r *mediasource.SeriesEvidence) (out []mediasource.Joined, unplaced int) {
	out = make([]mediasource.Joined, len(l.q.Episodes))
	if l.q.Order.KeyOrder {
		for i, e := range l.q.Episodes {
			out[i] = mediasource.Joined{Season: e.Season, Episode: e.Episode, Absolute: e.Absolute, OK: true}
		}
		return out, 0
	}
	ix := l.index(r)
	for i := range l.q.Episodes {
		e := &l.q.Episodes[i]
		same, rest := ix.at(e)
		extra := len(ix.extra[place{e.Season, e.Episode}]) > 0
		if same < 0 && len(rest) == 1 && !extra {
			same = rest[0]
		}
		if at, ok := ix.byID[e.ID]; same < 0 && len(rest) == 0 && ok && e.ID != 0 {
			same = at
		}
		if same < 0 {
			unplaced++
			continue
		}
		a := r.Catalogue.Episodes[same]
		out[i] = mediasource.Joined{Season: a.Season, Episode: a.Episode, Absolute: a.Absolute, OK: true}
	}
	return out, unplaced
}
