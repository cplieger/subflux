// Package episodematch says which episode a name means: that of a subtitle a site
// offers, or of a file in the archive of a season.
//
// Uploaders number by orders of their own, so a title that is surely another
// episode's outweighs a number. Titles are assigned to episodes one to one, by
// thresholds that were measured on real archives ([assignTitles]).
package episodematch

import (
	"maps"
	"slices"

	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/language"
)

// Episode is one of a series, in the order in which it was first shown.
type Episode struct {
	Title    string
	Season   int // 0 holds the specials
	Number   int
	Absolute int  // counted through all seasons, 0 if not known
	Shown    bool // it was shown already
}

// Series is every episode of a series.
type Series []Episode

type place struct{ season, number int }

func (e *Episode) place() place { return place{e.Season, e.Number} }

func placeOf(m epmarker.Marker) place { return place{m.Season, m.Episode} }

func (s Series) assign(names []Name) []int {
	titles := make([][]string, len(s))
	for i := range s {
		titles[i] = []string{s[i].Title}
	}
	return assignTitles(names, titles)
}

// Reading is what a name says about an episode it is offered for.
type Reading struct {
	// Refuted: its title is surely another episode's, or without one its numbers
	// are.
	Refuted bool
	// Titled: its title is surely this episode's.
	Titled bool
	// Numbered: it states this episode's number.
	Numbered bool
}

// Read reads one name that is offered for episode i.
func (s Series) Read(i int, name string) Reading {
	n := ReadName(name)
	fits, sure := s.numbered(i, &n, baseName(name))
	out := Reading{Numbered: fits && sure}
	switch s.assign([]Name{n})[0] {
	case i:
		out.Titled = true
	case unassigned:
		out.Refuted = !fits
	default:
		out.Refuted = true
	}
	return out
}

// numbered reports whether the numbers of a name can be those of episode i, and
// whether they are for certain. A number without a season counts through all
// seasons or begins anew in each: from the second season on nobody can tell.
func (s Series) numbered(i int, n *Name, base string) (fits, sure bool) {
	e := &s[i]
	if len(n.Claims) > 0 {
		return slices.ContainsFunc(n.Claims, func(c epmarker.Marker) bool { return placeOf(c) == e.place() }), true
	}
	a, ok := epmarker.Absolute(base)
	if !ok {
		return true, false
	}
	through := e.Absolute > 0 && a == e.Absolute
	return through || a == e.Number, e.Season == 1 && a == e.Number || through && !slices.ContainsFunc(s, func(o Episode) bool { return o.Season > 0 && o.Number == a && o.Absolute != a })
}

// Member is one file of an archive.
type Member struct {
	Name  string // with its folders
	Flags language.Flags
}

// Refusal is why an archive gives an episode no file.
type Refusal uint8

const (
	_ Refusal = iota
	// NoMember means that no file is this episode's, or none of the kind that is wanted.
	NoMember
	// OtherOrder means that the archive counts the episodes otherwise: its titles say
	// so, or it does not hold just those that were shown of the season.
	OtherOrder
)

// Choice is the file of an archive that is taken.
type Choice struct {
	Member   int // -1 for none
	Refusal  Refusal
	ByNumber bool // nothing but its number says that it is this episode
}

// Pick finds the file for episode i among members, all of them of one archive: by
// its title, and else by its number, if the archive counts the way the series does.
// For a person, who chose the archive, the number is enough. A special is only
// found by its title, since every list numbers those in its own way.
func (s Series) Pick(i int, members []Member, v language.Variant, person bool) Choice {
	raw := make([]string, len(members))
	for k := range members {
		raw[k] = members[k].Name
	}
	names := ReadPack(raw, s[i].Season)
	ident := s.assign(names)
	take := func(fits func(k int) bool) int {
		for k := range members {
			if members[k].Flags.Serves(v) && fits(k) {
				return k
			}
		}
		return -1
	}
	if k := take(func(k int) bool { return ident[k] == i }); k >= 0 {
		return Choice{Member: k}
	}
	if s[i].Season == 0 {
		return Choice{Member: -1, Refusal: NoMember}
	}
	if !person && (s.contradicts(names, ident) || !maps.Equal(s.held(names, ident, s[i].Season), s.shown(s[i].Season))) {
		return Choice{Member: -1, Refusal: OtherOrder}
	}
	k := take(func(k int) bool {
		return ident[k] == unassigned && len(names[k].Claims) == 1 && placeOf(names[k].Claims[0]) == s[i].place()
	})
	if k < 0 {
		return Choice{Member: -1, Refusal: NoMember}
	}
	return Choice{Member: k, ByNumber: true}
}

// contradicts reports whether a file with the title of one regular episode states
// the number of another.
func (s Series) contradicts(names []Name, ident []int) bool {
	for k, i := range ident {
		if i == unassigned || s[i].Season == 0 {
			continue
		}
		for _, c := range names[k].Claims {
			if slices.ContainsFunc(s, func(e Episode) bool { return e.place() == placeOf(c) }) && placeOf(c) != s[i].place() {
				return true
			}
		}
	}
	return false
}

// held are the regular episodes of a season that the names are for.
func (s Series) held(names []Name, ident []int, season int) map[place]bool {
	out := map[place]bool{}
	note := func(p place) {
		if p.season == season {
			out[p] = true
		}
	}
	for k, i := range ident {
		switch {
		case names[k].Special || i != unassigned && s[i].Season == 0:
		case i != unassigned:
			note(s[i].place())
		default:
			for _, c := range names[k].Claims {
				note(placeOf(c))
			}
		}
	}
	return out
}

// shown are the episodes of a season that were shown already.
func (s Series) shown(season int) map[place]bool {
	out := map[place]bool{}
	for i := range s {
		if s[i].Season == season && s[i].Shown {
			out[s[i].place()] = true
		}
	}
	return out
}
