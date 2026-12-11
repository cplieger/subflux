package search

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// identity is what one candidate's names say about the instance it is
// offered for.
type identity uint8

const (
	// identityOK: nothing contradicts the instance's media.
	identityOK identity = iota
	// identityContradicted: a title, year or episode the candidate claims
	// is not the instance's; the candidate is dropped.
	identityContradicted
	// identityUnconfirmed: nothing contradicts it, but nothing places it
	// either; it is offered for manual search only.
	identityUnconfirmed
	// identityPartial: it is the instance's media but covers only some of
	// its items; manual search only.
	identityPartial
)

// subject is what identity checks a candidate against: the instance's
// media, its titles, its year and its items' numberings in key order; for
// an episode, its series as 8.11 reads it, with each item's place in
// series.Items.
type subject struct {
	titles  []string
	numbers []media.Numbering
	index   []int
	series  episodematch.Series
	year    int
	kind    media.Kind
	// identifying is the scheme of the root's identifying id.
	identifying media.Scheme
}

// identify checks c against s: its title and year when it names them, a
// title-matched movie needing both years, then for an episode the episodes
// it claims (places). A candidate its adapter marks Unconfirmed, or matched
// by an id other than the root's identifying one with no matching title (a
// secondary id is the source's unchecked claim), is unconfirmed whatever its
// name. byNumber reports a name only its numbers place on the item, on a
// series whose numbers may follow another order.
func identify(s *subject, c *provider.Candidate) (id identity, byNumber bool) {
	if namesOther(s, c) {
		return identityContradicted, false
	}
	id, byNumber = s.places(c)
	if id != identityContradicted && c.MatchedBy == rank.ID && c.MatchedID != s.identifying && !namesTitle(s.titles, c.Title) {
		return identityUnconfirmed, false
	}
	return id, byNumber
}

// places is identify's verdict on c's media and episodes once nothing it
// names contradicts s: its Covers when they place it (readsCovers), whatever
// its name says, else its release name read by 8.11's steps over both
// numberings and the titles. Covers in none of the items' schemes leave c
// unconfirmed: no mapping between schemes is known.
func (s *subject) places(c *provider.Candidate) (id identity, byNumber bool) {
	if s.kind == media.Movie {
		if c.MatchedBy == rank.Title && (c.Year == 0 || s.year == 0) || c.Unconfirmed {
			return identityUnconfirmed, false
		}
		return identityOK, false
	}
	var fits, covered int
	if readsCovers(c) {
		if !s.sharesScheme(c.Covers) {
			return identityUnconfirmed, false
		}
		covered = coveredBy(s, c.Covers)
		fits = covered
	} else if !otherSeason(s, c.Release) {
		fits, covered, byNumber = s.readName(c)
	}
	switch {
	case fits == 0:
		return identityContradicted, false
	case c.Unconfirmed:
		return identityUnconfirmed, false
	case covered < len(s.numbers):
		return identityPartial, false
	}
	return identityOK, byNumber
}

// readsCovers reports whether c's Covers place the file, so they are read
// instead of its name: an id lookup set them, or the site's own episode
// list matched by the queried episode's title (Placed).
func readsCovers(c *provider.Candidate) bool {
	return len(c.Covers) > 0 && (c.MatchedBy == rank.ID || c.Placed)
}

// readName reads c's release name in c's language and English: how many of
// s's items it does not refute, how many it covers, and whether only its
// numbers place one. On an instance of several items a name covers an item
// only when it is titled for it or states a number.
func (s *subject) readName(c *provider.Candidate) (fits, covered int, byNumber bool) {
	ser := s.seriesIn(c.Lang)
	n := episodematch.ReadName(c.Release)
	_, absolute := epmarker.Absolute(filepath.Base(c.Release))
	states := len(n.Claims) > 0 || absolute
	for _, i := range s.index {
		id := episodematch.Identify(&ser, i, c.Release)
		if id.Refuted {
			continue
		}
		fits++
		if len(s.index) == 1 || id.Titled || states {
			covered++
			byNumber = byNumber || id.ByNumber
		}
	}
	return fits, covered, byNumber
}

// english is the title language every name is also read in.
const english = "eng"

// seriesIn is s's series with the title sets a name in lang is read
// against: lang's and English.
func (s *subject) seriesIn(lang language.Tag) episodematch.Series {
	ser := s.series
	ser.Languages = []string{english}
	if code, ok := language.ISO3(lang); ok && code != english {
		ser.Languages = []string{code, english}
	}
	return ser
}

// namesOther reports whether c's title, its release name standing for a
// title match's missing one, or its year is not s's: a year more than one
// off, both known.
func namesOther(s *subject, c *provider.Candidate) bool {
	switch {
	case c.Title != "":
		if !anyTitleMatches(s.titles, c.Title) {
			return true
		}
	case c.MatchedBy == rank.Title:
		if !anyReleaseNameMatches(s.titles, c.Release) {
			return true
		}
	}
	return c.Year != 0 && s.year != 0 && (c.Year-s.year > 1 || s.year-c.Year > 1)
}

// otherSeason reports whether name, claiming no episode, states a season
// none of s's items is in.
func otherSeason(s *subject, name string) bool {
	if len(epmarker.Claims(name)) > 0 || epmarker.StatesEpisode(name) {
		return false
	}
	season, ok := epmarker.Season(name)
	return ok && !slices.ContainsFunc(s.numbers, func(n media.Numbering) bool { return n.Season == season })
}

// sharesScheme reports whether a claim is in the scheme of one of s's items.
func (s *subject) sharesScheme(claims []media.Numbering) bool {
	return slices.ContainsFunc(claims, func(m media.Numbering) bool {
		return slices.ContainsFunc(s.numbers, func(n media.Numbering) bool { return n.Scheme == m.Scheme })
	})
}

// coveredBy is how many of s's items claims hold, place by place.
func coveredBy(s *subject, claims []media.Numbering) int {
	n := 0
	for _, it := range s.numbers {
		if holds(claims, it) {
			n++
		}
	}
	return n
}

// holds reports whether claims hold item's place: its scheme, season and
// episode. A claim in another scheme holds nothing, since the same season and
// episode name another episode there.
func holds(claims []media.Numbering, item media.Numbering) bool {
	return slices.Contains(claims, item)
}

// namesTitle reports whether title, known, is one of titles: positive
// evidence, where anyTitleMatches only finds no contradiction.
func namesTitle(titles []string, title string) bool {
	return title != "" && slices.ContainsFunc(titles, func(t string) bool { return t != "" && sameTitle(normalizeTitle(t), normalizeTitle(title)) })
}

// anyTitleMatches reports whether candidate is one of titles after
// normalization.
func anyTitleMatches(titles []string, candidate string) bool {
	return len(titles) == 0 || slices.ContainsFunc(titles, func(t string) bool { return titlesMatch(t, candidate) })
}

// anyReleaseNameMatches reports whether release names one of titles, its
// bracketed group tags dropped.
func anyReleaseNameMatches(titles []string, release string) bool {
	bare := groupTag.ReplaceAllString(release, "")
	cleaned := normalizeTitle(bare)
	return len(titles) == 0 || slices.ContainsFunc(titles, func(t string) bool { return releaseNamesTitle(t, bare, cleaned) })
}

// releaseNamesTitle reports whether bare's title part is title: the text
// before its first episode marker when it has one, else title or its
// undisambiguated forms as startsTitle finds them in cleaned. An empty title
// or name names anything.
func releaseNamesTitle(title, bare, cleaned string) bool {
	if i := epmarker.FirstIndex(bare); i >= 0 {
		return titlesMatch(title, bare[:i])
	}
	if title == "" || bare == "" {
		return true
	}
	return slices.ContainsFunc(undisambiguated(normalizeTitle(title)), func(t string) bool { return startsTitle(cleaned, t) })
}

// startsTitle reports whether t is found at a word start of cleaned and not
// followed by a sequel indicator, so "Dragon Ball" never names "Dragon Ball Z".
func startsTitle(cleaned, t string) bool {
	i := strings.Index(cleaned, t)
	if i < 0 || i > 0 && cleaned[i-1] != ' ' {
		return false
	}
	rest := cleaned[i+len(t):]
	if rest == "" {
		return true
	}
	if rest[0] != ' ' {
		return false
	}
	next, _, _ := strings.Cut(rest[1:], " ")
	return !sequelWords[next]
}

var groupTag = regexp.MustCompile(`\[[^\]]*\]`)

// sequelWords follow a title in a sequel's or spin-off's name.
var sequelWords = map[string]bool{
	"z": true, "gt": true, "super": true, "kai": true,
	"ii": true, "iii": true, "iv": true, "v": true, "vi": true, "vii": true, "viii": true, "ix": true, "x": true,
	"zero": true, "next": true, "go": true,
}

// titlesMatch compares two titles after normalization (sameTitle); an empty
// side matches anything, a side that normalizes to "" only another such side.
func titlesMatch(a, b string) bool {
	return a == "" || b == "" || sameTitle(normalizeTitle(a), normalizeTitle(b))
}

// sameTitle reports whether normalized titles a and b are one, either side
// read also without its trailing parenthesized groups: a source
// disambiguates a title ("Doctor Who (2005)", "The Office (US)") that sites
// often state bare. Only one side drops them, so "(US)" never matches "(UK)".
func sameTitle(a, b string) bool {
	return slices.Contains(undisambiguated(a), b) || slices.Contains(undisambiguated(b), a)
}

var trailingGroup = regexp.MustCompile(` ?\([^()]*\)$`)

// undisambiguated is normalized title t, then t less each of its trailing
// parenthesized groups in turn while something is left.
func undisambiguated(t string) []string {
	out := []string{t}
	for {
		m := trailingGroup.FindStringIndex(t)
		if len(m) == 0 || m[0] == 0 {
			return out
		}
		t = t[:m[0]]
		out = append(out, t)
	}
}

var titleSeparators = strings.NewReplacer(".", " ", "-", " ", "_", " ", ":", " ")

// normalizeTitle case folds s, drops its diacritics (NFKD, combining marks
// removed) and apostrophes, spells a dotless i and a fraction slash as i
// and "/", and folds its separators to single spaces, so "Amélie" is
// "amelie" and "Bob's" is "bobs". Invalid UTF-8 becomes U+FFFD first: NFKD
// passes an invalid byte through and can leave the letter after it
// composed. ToLower follows Fold for golang/go#46101 (Fold swaps
// Cherokee's two cases). Either would make a second pass change the result.
func normalizeTitle(s string) string {
	var b strings.Builder
	folded := strings.ToLower(cases.Fold().String(norm.NFKD.String(strings.ToValidUTF8(s, "\uFFFD"))))
	for _, r := range folded {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '\u2019', r == '\u02bc':
		case r == '\u0131':
			b.WriteByte('i')
		case r == '\u2044':
			b.WriteByte('/')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(titleSeparators.Replace(b.String())), " ")
}
