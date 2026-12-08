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
)

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // hugeParam: provider.Adapter takes the Query by value, so concurrent adapters never share one
	if q.Numbering.Season < 1 {
		return nil, &provider.Skipped{Cause: "no season number"}
	}
	if len(q.Titles) == 0 || strings.TrimSpace(q.Titles[0]) == "" {
		return nil, &provider.Skipped{Cause: "no title"}
	}
	index, err := a.index.GetOrFetch(ctx, "index", a.readIndex)
	if notFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s, ok := pickShow(index, q.Titles[0], q.Year)
	if !ok {
		return nil, nil
	}
	b, err := a.page(ctx, siteURL+"/tvshow-"+s.id+"-"+strconv.Itoa(q.Numbering.Season)+".html", maxPageBody)
	if notFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row, placed, ok := pickRow(parseSeason(string(b)), q.Numbering, q.EpisodeTitle)
	if !ok {
		return nil, nil
	}
	b, err = a.page(ctx, siteURL+"/episode-"+row.id+".html", maxPageBody)
	if notFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cands := parseBlocks(string(b), q.Langs)
	for i := range cands {
		c := &cands[i]
		c.Title = s.title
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
		return nil, provider.Fail(provider.Permanent, "the show index has no rows")
	}
	return index, nil
}

// pickRow is the season page's row for the episode at n titled title: the
// one row whose title is title's, placed there whatever its number, since
// the site keeps its own order where a show's orders differ; else n's own
// row, which only places the episode if the two orders agree there.
func pickRow(rows []episodeRow, n media.Numbering, title string) (row episodeRow, placed, ok bool) {
	var titled []episodeRow
	if title != "" {
		for _, r := range rows {
			if episodematch.SameTitle(r.title, title) {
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

// parseIndex reads the show index's rows.
func parseIndex(page string) []show {
	var out []show
	for _, row := range rowRe.FindAllStringSubmatch(page, -1) {
		m := showRe.FindStringSubmatch(row[1])
		if m == nil {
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

// pickShow is the one index row whose title folds to title's fold, else of
// several the one whose first year is year.
func pickShow(index []show, title string, year int) (show, bool) {
	want := fold(title)
	var found []show
	for _, s := range index {
		if want != "" && fold(s.title) == want {
			found = append(found, s)
		}
	}
	if len(found) > 1 {
		found = slices.DeleteFunc(found, func(s show) bool { return year == 0 || s.year != year })
	}
	if len(found) != 1 {
		return show{}, false
	}
	return found[0], true
}

// fold is a title as the index is matched: Unicode case folded, its
// diacritics and apostrophes dropped and any other run of punctuation or
// space one space, so "Belphégor" is "belphegor".
func fold(s string) string {
	var b strings.Builder
	for _, r := range cases.Fold().String(norm.NFKD.String(strings.ToValidUTF8(s, "\uFFFD"))) {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '\u2019', r == '\u02bc':
		case unicode.IsLetter(r), unicode.IsNumber(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// parseSeason reads a season page's episode rows.
func parseSeason(page string) []episodeRow {
	ms := episodeRe.FindAllStringSubmatch(page, -1)
	out := make([]episodeRow, 0, len(ms))
	for _, m := range ms {
		season, _ := strconv.Atoi(m[1])
		episode, _ := strconv.Atoi(m[2])
		out = append(out, episodeRow{id: m[3], title: strings.TrimSpace(html.UnescapeString(m[4])), season: season, episode: episode})
	}
	return out
}

// parseBlocks reads an episode page's subtitle blocks: one candidate per
// block whose flag maps to an asked tag.
func parseBlocks(page string, langs []language.Tag) []provider.Candidate {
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
			Flags:     provider.Flags(language.Flags{}, release),
			MatchedBy: rank.Title,
		})
	}
	return out
}
