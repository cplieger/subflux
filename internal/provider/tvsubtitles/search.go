package tvsubtitles

import (
	"context"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/cplieger/subflux/internal/episodematch"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// show is one row of the show index.
type show struct {
	id, title string
	year      int
}

// episodeRow is one row of a season page.
type episodeRow struct {
	id, title       string
	season, episode int
}

var (
	rowRe     = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	showRe    = regexp.MustCompile(`<a href="tvshow-(\d{1,9})-\d{1,4}\.html"><b>([^<]*)</b></a>`)
	yearsRe   = regexp.MustCompile(`<td>(\d{4})(?:-\d{4})?</td>\s*$`)
	episodeRe = regexp.MustCompile(`<td>(\d{1,4})x(\d{1,4})</td>\s*<td[^>]*><a href="episode-(\d{1,9})\.html"><b>([^<]*)</b></a>`)
	blockRe   = regexp.MustCompile(`(?s)<a href="/subtitle-(\d{1,9})\.html"><div [^>]*class="subtitlen"[^>]*>(.*?)</div></a>`)
	h5Re      = regexp.MustCompile(`(?s)<h5[^>]*>\s*<img src="images/flags/([a-z]{2})\.gif"[^>]*>([^<]*)</h5>`)
	regionRe  = regexp.MustCompile(`(?i)\s+\((?:US|UK)\)\s*$`)
	// placeholder is a source's stand-in for an untitled episode's title.
	placeholder = regexp.MustCompile(`(?i)^(?:episode|part)\s*#?\d{1,4}(?:\.\d{1,4})?$`)
)

// pageMark opens the title of every page the site serves of a season or an
// episode, one it lacks included, so a page without it is no answer.
const pageMark = "<title>TVsubtitles.net - Subtitles "

// sitePage reads the site's page at path, "" when it has none.
func (a *adapter) sitePage(ctx context.Context, path string) (string, error) {
	b, err := a.page(ctx, siteURL+path, maxPageBody)
	if notFound(err) {
		return "", nil
	}
	return string(b), err
}

// nothingOn is the answer for a page nothing was read from: none, or a
// failure when it is not the site's own page.
func nothingOn(page string) ([]provider.Candidate, error) {
	if page != "" && !strings.Contains(page, pageMark) {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the answer is not a page of the site"))
	}
	return nil, nil
}

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) {
	if q.Numbering.Season < 1 {
		return nil, &provider.Skipped{Cause: errtext.Say("no season number")}
	}
	if len(q.Titles) == 0 || strings.TrimSpace(q.Titles[0]) == "" {
		return nil, &provider.Skipped{Cause: errtext.Say("no title")}
	}
	index, err := a.index.GetOrFetch(ctx, "index", a.readIndex)
	if err != nil {
		return nil, err
	}
	s, ok := pickShow(index, q.Titles[0], q.Year)
	if !ok {
		return nil, nil
	}
	page, err := a.sitePage(ctx, "/tvshow-"+s.id+"-"+strconv.Itoa(q.Numbering.Season)+".html")
	if err != nil {
		return nil, err
	}
	rows := parseSeason(page)
	if len(rows) == 0 {
		return nothingOn(page)
	}
	row, placed, ok := pickRow(rows, q.Numbering, q.EpisodeTitle)
	if !ok {
		return nil, nil
	}
	if page, err = a.sitePage(ctx, "/episode-"+row.id+".html"); err != nil {
		return nil, err
	}
	cands := parseBlocks(page, q.Langs, q.Titles)
	if len(cands) == 0 {
		return nothingOn(page)
	}
	for i := range cands {
		c := &cands[i]
		c.Title, c.Year = q.Titles[0], s.year
		if placed {
			c.Covers, c.Placed = []media.Numbering{q.Numbering}, true
		} else {
			c.Unconfirmed = true
		}
	}
	return cands, nil
}

// readIndex reads the show index. An index with no rows is a page the site
// did not mean as its index, so it is an error and never kept.
func (a *adapter) readIndex(ctx context.Context) ([]show, error) {
	b, err := a.page(ctx, siteURL+"/tvshows.html", maxPageBody)
	if err != nil {
		return nil, err
	}
	index := parseIndex(string(b))
	if len(index) == 0 {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the show index has no rows"))
	}
	return index, nil
}

// pickRow is the season page's row for the episode at n titled title: the
// one row of n's season whose title is title's, placed there whatever its
// number, since the site keeps its own order where a show's orders differ;
// else n's own row, which only places the episode if the two orders agree
// there. A placeholder title ("Episode 3") is a number, so it places nothing.
func pickRow(rows []episodeRow, n media.Numbering, title string) (row episodeRow, placed, ok bool) {
	var titled []episodeRow
	if title != "" && !placeholder.MatchString(strings.TrimSpace(title)) {
		for _, r := range rows {
			if r.season == n.Season && episodematch.SameTitle(r.title, title) {
				titled = append(titled, r)
			}
		}
	}
	if len(titled) == 1 {
		return titled[0], true, true
	}
	for _, r := range rows {
		if r.season == n.Season && r.episode == n.Episode {
			return r, false, true
		}
	}
	return episodeRow{}, false, false
}

// parseIndex reads the show index's rows; a title over provider.MaxText
// bytes is no show's, and folding it would cost every search.
func parseIndex(page string) []show {
	var out []show
	for _, row := range rowRe.FindAllStringSubmatch(page, -1) {
		m := showRe.FindStringSubmatch(row[1])
		if len(m) < 3 || len(m[2]) > provider.MaxText {
			continue
		}
		s := show{id: m[1], title: strings.TrimSpace(html.UnescapeString(m[2]))}
		if y := yearsRe.FindStringSubmatch(row[1]); y != nil {
			s.year, _ = strconv.Atoi(y[1])
		}
		out = append(out, s)
	}
	return out
}

// pickShow is the index row for title and year: of the rows whose title
// folds to title's, else of the rows equal to it less a trailing (US) or
// (UK) tag (Bazarr+'s second pass), the one byYear keeps. A tagged title
// skips that pass when it names a row itself, and never reads a tagged row
// in it, so Shameless (US) is never Shameless (UK).
func pickShow(index []show, title string, year int) (show, bool) {
	want := fold(title)
	if want == "" {
		return show{}, false
	}
	s, ok, named := byYear(index, year, func(s show) bool { return fold(s.title) == want })
	bare, tagged := cutRegion(title)
	if ok || named && tagged {
		return s, ok
	}
	want = fold(bare)
	s, ok, _ = byYear(index, year, func(s show) bool {
		b, t := cutRegion(s.title)
		return (!tagged || !t) && fold(b) == want
	})
	return s, ok
}

// byYear is the one index row match keeps once a row whose first year is
// more than one off year, both known, is dropped as another show's, as
// search drops such a candidate, and of several the one whose first year is
// year; named reports that match kept any row.
func byYear(index []show, year int, match func(show) bool) (s show, ok, named bool) {
	var found []show
	for _, s := range index {
		if match(s) {
			found = append(found, s)
		}
	}
	named = len(found) > 0
	found = slices.DeleteFunc(found, func(s show) bool { return year != 0 && s.year != 0 && (s.year-year > 1 || year-s.year > 1) })
	if len(found) > 1 {
		found = slices.DeleteFunc(found, func(s show) bool { return year == 0 || s.year != year })
	}
	if len(found) != 1 {
		return show{}, false, named
	}
	return found[0], true, named
}

// cutRegion is title less a trailing " (US)" or " (UK)", and whether it had one.
func cutRegion(title string) (string, bool) {
	if loc := regionRe.FindStringIndex(title); loc != nil {
		return title[:loc[0]], true
	}
	return title, false
}

// fold is a title as the index is matched: Unicode case folded, its
// diacritics and apostrophes dropped, each symbol a word of its own and any
// other run of punctuation or space one space, so "Belphégor" is
// "belphegor" and "+1" is never "1". A candidate is stamped with the query
// title, so fold must not equate titles the engine's identity check tells
// apart.
func fold(s string) string {
	var b strings.Builder
	for _, r := range cases.Fold().String(norm.NFKD.String(strings.ToValidUTF8(s, "\uFFFD"))) {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '\u2019', r == '\u02bc':
		case unicode.IsLetter(r), unicode.IsNumber(r):
			b.WriteRune(r)
		case unicode.IsSymbol(r):
			b.WriteByte(' ')
			b.WriteRune(r)
			b.WriteByte(' ')
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// parseSeason reads a season page's episode rows, as parseIndex bounds
// their titles.
func parseSeason(page string) []episodeRow {
	ms := episodeRe.FindAllStringSubmatch(page, -1)
	out := make([]episodeRow, 0, len(ms))
	for _, m := range ms {
		if len(m[4]) > provider.MaxText {
			continue
		}
		season, _ := strconv.Atoi(m[1])
		episode, _ := strconv.Atoi(m[2])
		out = append(out, episodeRow{id: m[3], title: strings.TrimSpace(html.UnescapeString(m[4])), season: season, episode: episode})
	}
	return out
}

// parseBlocks reads an episode page's subtitle blocks: one candidate per
// block whose flag maps to an asked tag.
func parseBlocks(page string, langs []language.Tag, titles []string) []provider.Candidate {
	var out []provider.Candidate
	for _, m := range blockRe.FindAllStringSubmatch(page, -1) {
		h := h5Re.FindStringSubmatch(m[2])
		if h == nil {
			continue
		}
		tag, ok := languages.Tag(h[1])
		if !ok || !slices.Contains(langs, tag) {
			continue
		}
		release := strings.Join(strings.Fields(html.UnescapeString(h[2])), " ")
		out = append(out, provider.Candidate{
			Ref:       provider.NewRef(m[1]),
			Lang:      tag,
			Release:   release,
			Flags:     provider.Flags(language.Flags{}, titles, release),
			MatchedBy: rank.Title,
		})
	}
	return out
}
