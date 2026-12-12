package search

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
// it claims (places). A candidate its adapter marks Unconfirmed, matched by
// an id other than the root's identifying one with no title naming the root
// (a secondary id is the source's unchecked claim), or title-matched by a
// title carrying a disambiguator the root lacks, is unconfirmed whatever its
// name. byNumber reports a name only its numbers place on the item, on a
// series whose numbers may follow another order.
func identify(s *subject, c *provider.Candidate) (id identity, byNumber bool) {
	fit, year := nameFit(s, c)
	if fit == fitOther || s.yearOff(year) || s.yearOff(c.Year) {
		return identityContradicted, false
	}
	if fit == fitGrouped && year != 0 && s.year != 0 {
		fit = fitNamed
	}
	id, byNumber = s.places(c)
	if id != identityContradicted && unchecked(s, c, fit) {
		return identityUnconfirmed, false
	}
	return id, byNumber
}

// yearOff reports whether year and s's, both known, are more than one apart.
func (s *subject) yearOff(year int) bool {
	return year != 0 && s.year != 0 && (year-s.year > 1 || s.year-year > 1)
}

// unchecked reports whether c's match rests on a claim fit does not back: a
// secondary id with no title naming the root, or a title match whose title
// carries a disambiguator the root lacks.
func unchecked(s *subject, c *provider.Candidate, fit titleFit) bool {
	switch c.MatchedBy {
	case rank.ID:
		return c.MatchedID != s.identifying && fit != fitNamed
	case rank.Title:
		return fit == fitGrouped
	}
	return false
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

// nameFit is what c says of s's titles: its title when it has one, else a
// title match's release name; and the year it states after the title, 0
// when none.
func nameFit(s *subject, c *provider.Candidate) (fit titleFit, year int) {
	switch {
	case c.Title != "":
		return fitTitles(s.titles, c.Title, fitTitle)
	case c.MatchedBy == rank.Title:
		return fitRelease(s.titles, c.Release)
	}
	return fitUnknown, 0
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

// titleFit is what a site's title or a release name says of the root's
// titles.
type titleFit uint8

const (
	// fitOther: it names another title, or the root's with another
	// disambiguator ("The Office (UK)" for "The Office (US)").
	fitOther titleFit = iota
	// fitUnknown: there is nothing to compare, no root title or no name.
	fitUnknown
	// fitGrouped: a root title followed by a disambiguator only the name
	// carries ("Charmed (2018)" for "Charmed"): it may be another show of
	// that title, so it names the root only by stating the root's year.
	fitGrouped
	// fitNamed: one of the root's titles, its disambiguators dropped or
	// spelled as words ("The Office", "The Office US" for "The Office (US)").
	fitNamed
	// fitConflict is fitOther found against one root title; it outranks
	// another title's fitGrouped, since the root states its disambiguator.
	fitConflict
)

// fitTitles is the best fit of name against titles by fit func by, one normalized
// root title at a time: fitNamed by any, else fitOther when any conflicts.
// An empty name or no root title names anything.
func fitTitles(titles []string, name string, by func(t, name string) (titleFit, int)) (fit titleFit, year int) {
	if name == "" {
		return fitUnknown, 0
	}
	fit, known := fitOther, false
	for _, t := range titles {
		if t == "" {
			continue
		}
		known = true
		switch f, y := by(normalizeTitle(t), name); f {
		case fitNamed:
			return f, y
		case fitConflict:
			fit, year = f, 0
		case fitGrouped:
			if fit == fitOther {
				fit, year = f, y
			}
		}
	}
	switch {
	case !known:
		return fitUnknown, 0
	case fit == fitConflict:
		return fitOther, 0
	}
	return fit, year
}

// fitTitle is what a site's title says of normalized root title t (fitName).
func fitTitle(t, title string) (fit titleFit, year int) { return fitName(t, title, false) }

// fitScene is fitName for a release name's title part, where a year after
// the whole title is the name's own year, as scene names state it.
func fitScene(t, part string) (fit titleFit, year int) { return fitName(t, part, true) }

// fitName is what name says of normalized root title t. Each of t's forms
// is tried longest first: name is that form, or it is the form followed by
// disambiguators, fitGrouped after the whole title and fitConflict after a
// form that dropped the root's own. In a site title any parenthesized group
// disambiguates; in a scene name only a year or country, as a word or a
// group, and other groups are release metadata. A name that normalizes to
// "" names only such a title.
func fitName(t, name string, scene bool) (fit titleFit, year int) {
	n := normalizeTitle(name)
	for i, f := range undisambiguated(t) {
		for _, g := range spellings(f) {
			if n == g {
				return fitNamed, 0
			}
			rest, ok := strings.CutPrefix(n, g+" ")
			switch {
			case !ok:
			case scene && groupRun.MatchString(rest) && !disambiguatorTail(rest):
				return fitNamed, 0
			case !scene && !groupRun.MatchString(rest) || scene && !disambiguatorTail(rest):
			case i > 0:
				return fitConflict, 0
			case scene && yearWord.MatchString(rest):
				return fitNamed, yearIn(rest)
			default:
				return fitGrouped, yearIn(rest)
			}
		}
	}
	return fitOther, 0
}

// fitRelease is what release says of titles, its bracketed group tags
// dropped: by its title part (fitScene) when it has an episode marker, else
// by the first title form found at a word start of it (fitStart).
func fitRelease(titles []string, release string) (fit titleFit, year int) {
	bare := groupTag.ReplaceAllString(release, "")
	if i := epmarker.FirstIndex(bare); i >= 0 {
		return fitTitles(titles, bare[:i], fitScene)
	}
	return fitTitles(titles, bare, fitStart)
}

// fitStart is what release name bare, which states no episode, says of
// normalized root title t: by the first of t's forms (longest first) found
// at a word start of it and not followed by a sequel indicator, so "Dragon
// Ball" never names "Dragon Ball Z". A year after the whole title is the
// name's year, another disambiguator makes it fitGrouped, and any after a
// form that dropped the root's own fitConflict.
func fitStart(t, bare string) (fit titleFit, year int) {
	cleaned := normalizeTitle(bare)
	for i, f := range undisambiguated(t) {
		for _, g := range spellings(f) {
			next, ok := follows(cleaned, g)
			switch {
			case !ok:
			case !disambiguatorWord(next):
				return fitNamed, 0
			case i > 0:
				return fitConflict, 0
			case yearWord.MatchString(next):
				return fitNamed, yearIn(next)
			default:
				return fitGrouped, yearIn(next)
			}
		}
	}
	return fitOther, 0
}

// follows reports whether t is found at a word start of cleaned and not
// followed by a sequel indicator, with the word after it ("" at the end).
func follows(cleaned, t string) (next string, ok bool) {
	i := strings.Index(cleaned, t)
	if i < 0 || i > 0 && cleaned[i-1] != ' ' {
		return "", false
	}
	rest := cleaned[i+len(t):]
	if rest == "" {
		return "", true
	}
	if rest[0] != ' ' {
		return "", false
	}
	next, _, _ = strings.Cut(rest[1:], " ")
	return next, !sequelWords[next]
}

var groupTag = regexp.MustCompile(`\[[^\]]*\]`)

// sequelWords follow a title in a sequel's or spin-off's name.
var sequelWords = map[string]bool{
	"z": true, "gt": true, "super": true, "kai": true,
	"ii": true, "iii": true, "iv": true, "v": true, "vi": true, "vii": true, "viii": true, "ix": true, "x": true,
	"zero": true, "next": true, "go": true,
}

// countryWords are the country codes sources disambiguate a title by.
var countryWords = map[string]bool{"us": true, "uk": true, "gb": true, "au": true, "nz": true, "ca": true, "ie": true, "za": true}

var (
	groupRun  = regexp.MustCompile(`^\([^()]*\)(?: \([^()]*\))*$`)
	group     = regexp.MustCompile(`\([^()]*\)`)
	yearWord  = regexp.MustCompile(`^(?:19|20)\d\d$`)
	yearGroup = regexp.MustCompile(`(?:^|\()((?:19|20)\d\d)(?:\)|$)`)
)

// disambiguatorTail reports whether normalized text after a title in a
// release name disambiguates it: one year or country word, or a run of
// parenthesized groups holding a disambiguatorWord group.
func disambiguatorTail(s string) bool {
	if !groupRun.MatchString(s) {
		return disambiguatorWord(s)
	}
	return slices.ContainsFunc(group.FindAllString(s, -1), disambiguatorWord)
}

// disambiguatorWord reports whether a release name's word after a title is
// a disambiguator: a year or a country word, bare or as a whole group.
func disambiguatorWord(w string) bool {
	if inner, ok := strings.CutPrefix(w, "("); ok {
		w, ok = strings.CutSuffix(inner, ")")
		if !ok {
			return false
		}
	}
	return yearWord.MatchString(w) || countryWords[w]
}

// yearIn is the first year a disambiguator states, 0 when none.
func yearIn(disambiguator string) int {
	m := yearGroup.FindStringSubmatch(disambiguator)
	if m == nil {
		return 0
	}
	y, _ := strconv.Atoi(m[1])
	return y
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

var groupParens = strings.NewReplacer("(", "", ")", "")

// spellings are normalized form f and, when it has groups, f with them
// spelled as words, as release names write them ("The.Office.US").
func spellings(f string) []string {
	if w := groupParens.Replace(f); w != f {
		return []string{f, w}
	}
	return []string{f}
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
