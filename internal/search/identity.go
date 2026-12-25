package search

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/titlenorm"
)

// identity is what one candidate's names say about the title it is
// offered for.
type identity uint8

const (
	// identityOK: nothing contradicts the title's media.
	identityOK identity = iota
	// identityContradicted: a title, year or episode the candidate claims
	// is not the title's; the candidate is dropped.
	identityContradicted
	// identityUnconfirmed: nothing contradicts it, but nothing places it
	// either; it is offered for manual search only.
	identityUnconfirmed
	// identityPartial: it is for a part of the video only, or for more than that.
	identityPartial
)

// subject is what a candidate is checked against: the titles, the year and which
// public list the number of the title is from.
type subject struct {
	series      episodematch.Series // of an episode: all of them
	episodes    []int               // the places in series that the video holds
	doubted     []store.Episode     // numbers that mean another episode in another order
	unordered   bool                // nobody knows which do
	titles      []string
	year        int
	kind        media.Kind
	identifying media.Scheme
}

// identify checks c against s: its title and year when it names them. One found
// by its title alone needs both years. One its adapter marks Unconfirmed, one
// found by another number than the title's own with no title naming it, and one
// whose title carries an addition the title lacks are unconfirmed.
func identify(s *subject, c *provider.Candidate) identity {
	fit, year := nameFit(s, c)
	if fit == fitOther || s.yearOff(year) || s.yearOff(c.Year) {
		return identityContradicted
	}
	if fit == fitGrouped && year != 0 && s.year != 0 {
		fit = fitNamed
	}
	placed := identityOK
	if s.kind == media.Episode {
		switch {
		case !c.Placed:
			placed = s.placed(c.Release)
		case len(s.episodes) > 1:
			placed = identityPartial // it is for the one that was asked for
		}
	}
	switch {
	case placed == identityContradicted:
		return placed
	case unchecked(s, c, fit), c.Unconfirmed, s.kind == media.Movie && c.MatchedBy == rank.Title && (c.Year == 0 || s.year == 0):
		return identityUnconfirmed
	}
	return placed
}

// placed says whether a release name is for the episodes of the video. One that
// states neither a number nor a title is, since the site was asked for that very
// episode; but not for a video that holds several.
func (s *subject) placed(name string) identity {
	if len(epmarker.Claims(name)) == 0 && !epmarker.StatesEpisode(name) {
		if season, stated := epmarker.Season(name); stated && !slices.ContainsFunc(s.episodes, func(i int) bool { return s.series[i].Season == season }) {
			return identityContradicted
		}
	}
	fits, held, titled := 0, 0, false
	if len(s.episodes) == 0 {
		return identityContradicted
	}
	for _, i := range s.episodes {
		got := s.series.Read(i, name)
		if got.Refuted {
			continue
		}
		fits++
		if len(s.episodes) == 1 || got.Titled || got.Numbered {
			held++
		}
		titled = titled || got.Titled
	}
	switch {
	case fits == 0:
		return identityContradicted
	case held < len(s.episodes), !titled && s.claimsOthers(name):
		return identityPartial
	}
	return identityOK
}

// claimsOthers reports whether name states an episode that the video does not hold.
func (s *subject) claimsOthers(name string) bool {
	return slices.ContainsFunc(epmarker.Claims(filepath.Base(name)), func(c epmarker.Marker) bool {
		return !slices.ContainsFunc(s.episodes, func(i int) bool { return s.series[i].Season == c.Season && s.series[i].Number == c.Episode })
	})
}

// certain reports whether name says of each episode of the video that it is that
// one: by its title, or by numbers that are known to be counted as the series is,
// since the release of the video itself has the same. A title and a number that
// contradict each other, the name of another series, the number of a special, which
// every list counts in its own way, and one that means another episode in another
// order are not certain.
func (s *subject) certain(name, video string) bool {
	if part := epmarker.FirstIndex(filepath.Base(name)); part > 0 {
		if fit, _ := fitRelease(s.titles, filepath.Base(name)); fit == fitOther {
			return false
		}
	}
	states := len(epmarker.Claims(filepath.Base(name))) > 0
	return !slices.ContainsFunc(s.episodes, func(i int) bool {
		got := s.series.Read(i, name)
		switch {
		case got.Titled:
			return states && !got.Numbered && s.series[i].Season > 0
		case s.series[i].Season == 0, s.unordered, slices.Contains(s.doubted, store.Episode{Season: s.series[i].Season, Number: s.series[i].Number}):
			return true
		}
		return !got.Numbered || !s.series.Read(i, video).Numbered
	})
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
	default:
		return false
	}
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

// fitTitles is the best fit of name against titles, judged by by one
// normalized root title at a time: fitNamed by any, else fitOther when any
// conflicts.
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
		switch f, y := by(titlenorm.Normalize(t), name); f {
		case fitNamed:
			return f, y
		case fitConflict:
			fit, year = f, 0
		case fitGrouped:
			if fit == fitOther {
				fit, year = f, y
			}
		case fitOther, fitUnknown:
			// another title leaves fit as it is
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
	n := titlenorm.Normalize(name)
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
	cleaned := titlenorm.Normalize(bare)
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
