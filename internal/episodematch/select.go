package episodematch

import (
	"slices"

	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Member is one pack member: its name as the archive lists it, folders
// included, and the variant flags the caller read from it.
type Member struct {
	Name  string
	Flags language.Flags
}

// Input is one pack offered for one item and variant.
type Input struct {
	Series Series
	// Members are in archive order.
	Members []Member
	// Item is the index in Series.Items of the episode the pack is for.
	Item int
	// Holds is how many episodes the video holds, 0 when unknown: a member
	// that claims more runs on past its end.
	Holds int
	// Span: the pack is one of several seasons, so a number that states none
	// may be of another.
	Span    bool
	Variant language.Variant
	// Manual is a user's pick, which no count or undetermined order refuses:
	// past a title it takes the group the orders agree on, else the one the
	// series' own order names.
	Manual bool
}

// Refusal is why a pack gives the item no member.
type Refusal uint8

const (
	_ Refusal = iota
	// NoMember means no member is the item's, or none of them serves the
	// variant.
	NoMember
	// EpisodeCount means under every compatible order the pack's distinct regular
	// episodes differ from the items of the item's season.
	EpisodeCount
	// OrderUndetermined means no order is compatible with the pack.
	OrderUndetermined
)

// Choice is Select's answer: one member taken, members to compare against
// the reference track (the one with the highest confidence is taken), or a
// refusal.
type Choice struct {
	// Compare lists, in archive order, every serving member of each group the
	// disagreeing orders name.
	Compare []int
	// Member is the member taken, -1 when none.
	Member  int
	Refusal Refusal
	// ByNumber is set when a number, not a confident title, chose Member or
	// Compare.
	ByNumber bool
	// Doubtful is set with it when the number may be another episode's: an
	// order of the series is not known, or its season is not stated in a pack
	// of several.
	Doubtful bool
}

func taken(i int, byNumber bool) Choice { return Choice{Member: i, ByNumber: byNumber} }

func refused(r Refusal) Choice { return Choice{Member: -1, Refusal: r} }

// pack is one Select call's members as read: each name, and ident, each
// member's identity (an episode, else unassigned and identified by its
// claims).
type pack struct {
	names   []Name
	members []Member
	ident   []int
	target  int
	variant language.Variant
	manual  bool
	holds   int
}

// Select runs its matching steps over in, first matching step: a confident
// title (the only evidence for a special), the count under each compatible
// order, then the number the orders agree on, or the members they disagree
// over.
func Select(in *Input) Choice {
	s := newSeries(&in.Series, in.Item)
	ch := s.choose(in)
	named := ch.Compare
	if ch.Member >= 0 {
		named = []int{ch.Member}
	}
	ch.Doubtful = ch.ByNumber && (s.partial || in.Span && slices.ContainsFunc(named, func(i int) bool { return loose(in.Members[i].Name) }))
	return ch
}

func (s *series) choose(in *Input) Choice {
	item := &in.Series.Items[in.Item]
	target := s.items[in.Item]
	names := make([]string, len(in.Members))
	for i, m := range in.Members {
		names[i] = m.Name
	}
	p := pack{names: ReadPack(names, item.SeriesNumbering.Season), members: in.Members, variant: in.Variant, target: target, manual: in.Manual, holds: in.Holds}
	p.ident = s.assign(p.names)
	if i, ok := p.firstServing(p.titled()); ok {
		return taken(i, false)
	}
	if item.Numbering.Season == 0 || item.SeriesNumbering.Season == 0 {
		return refused(NoMember)
	}
	compat := s.compatible(p.names, p.ident)
	season := item.SeriesNumbering.Season
	shared, extra := in.Series.seasonItems(season)
	kept := p.counted(s, compat, season, shared, extra)
	if extra > 0 && slices.Contains(kept, s.own) {
		s.partial = true // the aired season may be as long, with other episodes at these numbers
	}
	switch {
	case in.Manual:
	case len(compat) == 0:
		return refused(OrderUndetermined)
	case len(kept) == 0, p.overruns(s, kept, in.Series.Items, season):
		return refused(EpisodeCount)
	}
	if s.index == indexFalse {
		return p.take(p.group(s.episodes[target].aired))
	}
	groups, agree := p.named(s, kept)
	switch {
	case agree:
		return p.take(groups[0])
	case in.Manual:
		return p.take(p.group(place{season, item.SeriesNumbering.Episode}))
	case len(groups) == 0:
		return refused(NoMember)
	}
	return p.compare(groups)
}

// counted keeps the orders under which the pack's count equals the root's
// items in season: shared, and for the series' own order extra more.
func (p *pack) counted(s *series, orders []int, season, shared, extra int) []int {
	var kept []int
	for _, o := range orders {
		want := shared
		if o == s.own {
			want += extra
		}
		if s.count(o, p.names, p.ident, season) == want {
			kept = append(kept, o)
		}
	}
	return kept
}

// compare answers every serving member of groups, in archive order.
func (p *pack) compare(groups [][]int) Choice {
	var compare []int
	for i := range p.members {
		if p.serves(i) && slices.ContainsFunc(groups, func(g []int) bool { return slices.Contains(g, i) }) {
			compare = append(compare, i)
		}
	}
	if compare == nil {
		return refused(NoMember)
	}
	return Choice{Member: -1, Compare: compare, ByNumber: true}
}

// serves reports whether member i may be taken for the variant: a person's
// pick alone may hold more than the video.
func (p *pack) serves(i int) bool {
	return p.members[i].Flags.Serves(p.variant) && (p.manual || p.holds == 0 || len(p.names[i].Claims) <= p.holds)
}

func (p *pack) titled() []int {
	var out []int
	for i, e := range p.ident {
		if e == p.target {
			out = append(out, i)
		}
	}
	return out
}

func (p *pack) firstServing(members []int) (int, bool) {
	i := slices.IndexFunc(members, p.serves)
	if i < 0 {
		return 0, false
	}
	return members[i], true
}

// group is the members claiming at, less every member assigned to another
// episode than the item's.
func (p *pack) group(at place) []int {
	var out []int
	for i, n := range p.names {
		if (p.ident[i] == unassigned || p.ident[i] == p.target) &&
			slices.ContainsFunc(n.Claims, func(c epmarker.Marker) bool { return placeOf(c) == at }) {
			out = append(out, i)
		}
	}
	return out
}

// take takes group's first serving member, one no folder sets apart before
// one that a folder does. Bare numbers in several such folders are no
// versions of one episode ("DVD A/01", "DVD B/01"), so they are compared, but
// for a person's pick.
func (p *pack) take(group []int) Choice {
	var set []int
	for _, i := range group {
		switch {
		case !p.serves(i):
		case p.names[i].apart == "":
			return taken(i, true)
		default:
			set = append(set, i)
		}
	}
	switch {
	case set == nil:
		return refused(NoMember)
	case p.manual || !slices.ContainsFunc(set, func(i int) bool { return p.names[i].apart != p.names[set[0]].apart }):
		return taken(set[0], true)
	}
	return Choice{Member: -1, Compare: set, ByNumber: true}
}

// overruns reports whether a bare number of season is above every episode of
// it in each of orders: the pack then counts through the whole series
// ("Season 2/14").
func (p *pack) overruns(s *series, orders []int, items []mediasource.Item, season int) bool {
	last := 0
	for _, o := range orders {
		for _, at := range s.orders[o].places {
			if at.Listed && at.Season == season {
				last = max(last, at.Episode)
			}
		}
	}
	for i := range items {
		if n := items[i].SeriesNumbering; n.Season == season {
			last = max(last, n.Episode)
		}
	}
	return slices.ContainsFunc(p.names, func(n Name) bool {
		return n.Bare && slices.ContainsFunc(n.Claims, func(c epmarker.Marker) bool { return c.Season == season && c.Episode > last })
	})
}

// named returns the distinct non-empty groups the orders listing the item's
// episode name at its place in each, and whether every one of those orders
// names the same group.
func (p *pack) named(s *series, orders []int) (groups [][]int, agree bool) {
	none := false
	for _, o := range orders {
		at := s.orders[o].places[p.target]
		if !at.Listed {
			continue
		}
		g := p.group(place{at.Season, at.Episode})
		switch {
		case g == nil:
			none = true
		case !slices.ContainsFunc(groups, func(h []int) bool { return slices.Equal(h, g) }):
			groups = append(groups, g)
		}
	}
	return groups, len(groups) == 1 && !none
}

// Identity is what a single name says about the item it is offered for.
type Identity struct {
	// Refuted: its title is confidently another episode's, or, with no such
	// title, its numbers match none of the item's.
	Refuted bool
	// Titled: its title is confidently the item's episode.
	Titled bool
	// ByNumber: on a series whose numbers may follow another order, nothing
	// but its numbers says it is the item's episode.
	ByNumber bool
	// Ambiguous: its number is another episode's in an order the series is
	// known in ("Firefly S01E01"), or one of no season is another's absolute
	// one.
	Ambiguous bool
	// Silent: it states neither a title of the series nor a number.
	Silent bool
}

// Identify reads one release or file name, its folders included, offered for
// Items[item]. Its numbers match the item when a claim is its Numbering or
// SeriesNumbering, or, with no claim, no folder states another season
// (InOtherFolder) and the number it states with no season is its aired
// absolute number or either numbering's episode. On an index-false series
// the numbers are trusted and the title is never read.
func Identify(s *Series, item int, name string) Identity {
	it := &s.Items[item]
	base := baseName(name)
	n := ReadName(name)
	if n.Claims == nil {
		n.claim(folderClaims(name, it.SeriesNumbering.Season))
	}
	fits := !InOtherFolder(it, name) && numbersFit(it, &n, base)
	id := Identity{Refuted: !fits}
	counted := false
	if fits && len(n.Claims) == 0 {
		counted = id.readSeasonless(s, it, base)
	}
	ser := newSeries(s, item)
	if ser.index == indexFalse {
		return id
	}
	switch e := ser.assign([]Name{n})[0]; e {
	case ser.items[item]:
		return Identity{Titled: true}
	case unassigned:
		id.ByNumber = !id.Refuted
		id.Ambiguous = id.Ambiguous || fits && !id.Silent && !counted && ser.ambiguous(it, ser.items[item])
		return id
	}
	return Identity{Refuted: true}
}

// readSeasonless reads a base name with no season that fits it: whether it
// states any number, and whether that is another item's absolute one. counted
// reports it's own, which counts through the series and changes in no order.
func (id *Identity) readSeasonless(s *Series, it *mediasource.Item, base string) (counted bool) {
	number, stated := epmarker.Absolute(base)
	if !stated {
		id.Silent = epmarker.Count(base) == 0
		return false
	}
	if number == it.Absolute {
		return true
	}
	id.Ambiguous = number > 0 && slices.ContainsFunc(s.Items, func(x mediasource.Item) bool { return x.Absolute == number })
	return false
}

// ambiguous reports whether a number of it, episode e, is another episode's
// in one of s's known orders.
func (s *series) ambiguous(it *mediasource.Item, e int) bool {
	return s.partial || slices.ContainsFunc(s.orders, func(o order) bool {
		return o.another(place{it.Numbering.Season, it.Numbering.Episode}, e) ||
			o.another(place{it.SeriesNumbering.Season, it.SeriesNumbering.Episode}, e)
	})
}

func numbersFit(it *mediasource.Item, n *Name, base string) bool {
	if len(n.Claims) > 0 {
		return slices.ContainsFunc(n.Claims, func(c epmarker.Marker) bool {
			p := placeOf(c)
			return p == place{it.Numbering.Season, it.Numbering.Episode} ||
				p == place{it.SeriesNumbering.Season, it.SeriesNumbering.Episode}
		})
	}
	a, ok := epmarker.Absolute(base)
	return !ok || it.Absolute > 0 && a == it.Absolute || a == it.Numbering.Episode || a == it.SeriesNumbering.Episode
}
