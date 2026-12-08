package moviesubtitles

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// hit is one film a search answered: its title and other title, and full,
// the two unsplit, when it has an other title.
type hit struct {
	id, title, other, full string
	year                   int
}

var (
	hitRe     = regexp.MustCompile(`<a href="/movie-(\d{1,9})\.html">([^<]{1,512})</a>`)
	hitYearRe = regexp.MustCompile(`^(.+) \((\d{4})\)$`)
	// articleRe is a title whose leading article the site wrote last, as in
	// its recorded "Happy Film, The", "Film with Me in It, A" and "Signora
	// senza camelie, La"; the other articles, of the languages its labels
	// name, are unrecorded (testdata/README.md).
	articleRe = regexp.MustCompile(`^(.+), (The|A|An|Az|Le|La|Les|L'|L’|Un|Une|El|Los|Las|Una|Il|Lo|I|Gli|Uno|Der|Die|Das|Ein|Eine|O|Os|As|Um|Uma)$`)
	// canonicalRe is a film page's own address, which names its film id.
	canonicalRe = regexp.MustCompile(`<link rel="canonical" href="` + regexp.QuoteMeta(siteURL) + `/movie-(\d{1,9})\.html">`)
	blockRe     = regexp.MustCompile(`(?s)<a href="/subtitle-(\d{1,9})\.html" title="Download ([^"<>]{1,64}) subtitles">(.*?)</a>`)
	boldRe      = regexp.MustCompile(`<b>([^<]*)</b>`)
	partsRe     = regexp.MustCompile(`title="parts">\s*(\d{1,4})\s*<`)
)

// resultsMarker is on every recorded search answer, hits or none, so a page
// without it is no answer to the search.
const resultsMarker = `<p class="description">Search results</p>`

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // hugeParam: provider.Adapter takes the Query by value, so concurrent adapters never share one
	if len(q.Titles) == 0 || strings.TrimSpace(q.Titles[0]) == "" {
		return nil, &provider.Skipped{Cause: errtext.Say("no title")}
	}
	if q.Year == 0 {
		return nil, &provider.Skipped{Cause: errtext.Say("no year")}
	}
	h, title, err := a.find(ctx, &q)
	if err != nil || title == "" {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, siteURL+"/movie-"+h.id+".html", http.NoBody)
	if err != nil {
		return nil, err
	}
	b, err := a.read(req, maxPageBody)
	if notFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	page := string(b)
	// Every block is stamped with the hit's identity, so the page must be
	// the hit's film.
	if c := canonicalRe.FindStringSubmatch(page); len(c) < 2 || c[1] != h.id {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the film page is not the searched film's"))
	}
	cands := parseBlocks(page, q.Langs, q.Titles)
	for i := range cands {
		c := &cands[i]
		c.Title, c.Year = title, h.year
		if c.Release == "" {
			c.Release = title
		}
	}
	return cands, nil
}

// find is the one film q names, with the query title that matched it, ""
// for none: the title and year are searched, then the title alone only
// when no hit matches.
func (a *adapter) find(ctx context.Context, q *provider.Query) (hit, string, error) {
	first := strings.TrimSpace(q.Titles[0])
	for _, text := range []string{first + " " + strconv.Itoa(q.Year), first} {
		b, err := a.search(ctx, text)
		if notFound(err) {
			return hit{}, "", nil
		}
		if err != nil {
			return hit{}, "", err
		}
		page := string(b)
		if !strings.Contains(page, resultsMarker) {
			return hit{}, "", provider.Fail(provider.Permanent, errtext.Say("the search answer is not a results page"))
		}
		h, title, n := pickHit(parseHits(page), q.Titles, q.Year)
		if n > 0 {
			return h, title, nil
		}
	}
	return hit{}, "", nil
}

// search POSTs text as the site's search form does.
func (a *adapter) search(ctx context.Context, text string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, siteURL+"/search.php", strings.NewReader(url.Values{"q": {text}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.read(req, maxPageBody)
}

// parseHits reads a search page's films, each once.
func parseHits(page string) []hit {
	var out []hit
	seen := map[string]bool{}
	for _, m := range hitRe.FindAllStringSubmatch(page, -1) {
		t := hitYearRe.FindStringSubmatch(strings.TrimSpace(html.UnescapeString(m[2])))
		if t == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		year, _ := strconv.Atoi(t[2])
		name := strings.TrimSpace(t[1])
		h := hit{id: m[1], title: name, year: year}
		if title, other, ok := splitOther(name); ok {
			h.title, h.other, h.full = title, other, name
		}
		out = append(out, h)
	}
	return out
}

// splitOther splits "Title (other title)" at its last balanced parenthesised
// group, so the other title of "Jag är nyfiken - en film i blått (I Am
// Curious (Blue))" is "I Am Curious (Blue)".
func splitOther(s string) (title, other string, ok bool) {
	if !strings.HasSuffix(s, ")") {
		return "", "", false
	}
	depth := 0
	for i := len(s) - 1; i > 0; i-- {
		switch s[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				title, other = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:len(s)-1])
				return title, other, s[i-1] == ' ' && title != "" && other != ""
			}
		}
	}
	return "", "", false
}

// wanted is a query title and its fold.
type wanted struct{ title, fold string }

// pickHit is the hit of year one of whose names folds to one of titles',
// with the query title it matched, and n the number of such hits: the
// search reads a film only when n is 1.
func pickHit(hits []hit, titles []string, year int) (h hit, title string, n int) {
	var want []wanted
	for _, t := range titles {
		if f := fold(t); f != "" {
			want = append(want, wanted{title: strings.TrimSpace(t), fold: f})
		}
	}
	for _, c := range hits {
		if c.year != year {
			continue
		}
		if t, ok := matchName(c, want); ok {
			h, title, n = c, t, n+1
		}
	}
	if n != 1 {
		return hit{}, "", n
	}
	return h, title, 1
}

// matchName is the query title of want that one of the hit's names folds to,
// each name read as written and with a trailing article moved to the front.
func matchName(h hit, want []wanted) (string, bool) {
	for _, s := range []string{h.title, h.other, h.full} {
		if s == "" {
			continue
		}
		forms := []string{s}
		if m := articleRe.FindStringSubmatch(s); m != nil {
			sep := " "
			if strings.HasSuffix(m[2], "'") || strings.HasSuffix(m[2], "’") {
				sep = ""
			}
			forms = append(forms, m[2]+sep+m[1])
		}
		for _, f := range forms {
			if i := slices.IndexFunc(want, func(w wanted) bool { return w.fold == fold(f) }); i >= 0 {
				return want[i].title, true
			}
		}
	}
	return "", false
}

// fold is a title as hits are matched: Unicode case folded, its diacritics
// and apostrophes dropped, each symbol a word of its own and any other run
// of punctuation or space one space, so "Amélie" is "amelie" and "+1" is
// never "1". A hit is stamped with the query title it matched, so fold must
// not equate titles the engine's identity check tells apart.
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

// parseBlocks reads a film page's subtitle blocks: one candidate per block
// of one part whose label maps to an asked tag.
func parseBlocks(page string, langs []language.Tag, titles []string) []provider.Candidate {
	var out []provider.Candidate
	for _, m := range blockRe.FindAllStringSubmatch(page, -1) {
		label := strings.ToLower(html.UnescapeString(m[2]))
		tag, ok := languages.Tag(label)
		if !ok || !slices.Contains(langs, tag) || !onePart(m[3]) {
			continue
		}
		release := releaseOf(m[3], label)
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

// onePart reports whether a block has one parts cell and it reads 1. A block
// of several parts is a subtitle split per disc and an item has one video,
// so a block whose count cannot be read is refused too.
func onePart(block string) bool {
	ps := partsRe.FindAllStringSubmatch(block, 2)
	if len(ps) != 1 {
		return false
	}
	n, err := strconv.Atoi(ps[0][1])
	return err == nil && n == 1
}

// releaseOf is a block's release: its <b> text, "<title> <year> <label>
// subtitles (<release>)", within those parentheses, "" when it names none
// or is longer than provider.MaxText.
func releaseOf(block, label string) string {
	b := boldRe.FindStringSubmatch(block)
	if len(b) < 2 || len(b[1]) > provider.MaxText {
		return ""
	}
	text := strings.Join(strings.Fields(html.UnescapeString(b[1])), " ")
	_, rest, ok := strings.Cut(text, " "+label+" subtitles (")
	if !ok {
		return ""
	}
	release, ok := strings.CutSuffix(rest, ")")
	if !ok {
		return ""
	}
	return strings.TrimSpace(release)
}
