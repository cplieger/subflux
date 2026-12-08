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

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// hit is one film a search answered.
type hit struct {
	id, title, other string
	year             int
}

var (
	hitRe     = regexp.MustCompile(`<a href="/movie-(\d{1,9})\.html">([^<]{1,512})</a>`)
	hitTextRe = regexp.MustCompile(`^(.*?)(?: \(([^()]*)\))? \((\d{4})\)$`)
	// articleRe is a title whose leading article the site wrote last, as
	// in its recorded "Happy Film, The" and "Signora senza camelie, La".
	articleRe = regexp.MustCompile(`^(.+), (The|A|An|La)$`)
	blockRe   = regexp.MustCompile(`(?s)<a href="/subtitle-(\d{1,9})\.html" title="Download ([^"<>]{1,64}) subtitles">(.*?)</a>`)
	boldRe    = regexp.MustCompile(`<b>([^<]*)</b>`)
	partsRe   = regexp.MustCompile(`title="parts">\s*(\d{1,4})\s*<`)
	releaseRe = regexp.MustCompile(`\(([^()]*)\)$`)
)

func (a *adapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // hugeParam: provider.Adapter takes the Query by value, so concurrent adapters never share one
	if len(q.Titles) == 0 || strings.TrimSpace(q.Titles[0]) == "" {
		return nil, &provider.Skipped{Cause: "no title"}
	}
	if q.Year == 0 {
		return nil, &provider.Skipped{Cause: "no year"}
	}
	h, name, err := a.find(ctx, &q)
	if err != nil || name == "" {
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
	cands := parseBlocks(string(b), q.Langs, q.Titles)
	for i := range cands {
		c := &cands[i]
		c.Title, c.Year = name, h.year
		if c.Release == "" {
			c.Release = name
		}
	}
	return cands, nil
}

// find is the one film q names, name "" for none: the title and year are
// searched, then the title alone only when no hit matches.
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
		h, name, n := pickHit(parseHits(string(b)), q.Titles, q.Year)
		if n > 0 {
			return h, name, nil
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
	for _, m := range hitRe.FindAllStringSubmatch(page, -1) {
		t := hitTextRe.FindStringSubmatch(strings.TrimSpace(html.UnescapeString(m[2])))
		if t == nil || slices.ContainsFunc(out, func(h hit) bool { return h.id == m[1] }) {
			continue
		}
		year, _ := strconv.Atoi(t[3])
		out = append(out, hit{id: m[1], title: strings.TrimSpace(t[1]), other: strings.TrimSpace(t[2]), year: year})
	}
	return out
}

// pickHit is the hit of year whose title or other title folds to one of
// titles', with the name that matched, and n the number of such hits: the
// search reads a film only when n is 1.
func pickHit(hits []hit, titles []string, year int) (h hit, name string, n int) {
	var want []string
	for _, t := range titles {
		if f := fold(t); f != "" {
			want = append(want, f)
		}
	}
	for _, c := range hits {
		if c.year != year {
			continue
		}
		if m, ok := matchName(c, want); ok {
			h, name, n = c, m, n+1
		}
	}
	if n != 1 {
		return hit{}, "", n
	}
	return h, name, 1
}

// matchName is the hit's title or other title, its trailing article moved
// to the front, whose fold is one of want.
func matchName(h hit, want []string) (string, bool) {
	for _, s := range []string{h.title, h.other} {
		if m := articleRe.FindStringSubmatch(s); m != nil {
			s = m[2] + " " + m[1]
		}
		if s != "" && slices.Contains(want, fold(s)) {
			return s, true
		}
	}
	return "", false
}

// fold is a title as hits are matched: Unicode case folded, its diacritics
// and apostrophes dropped and any other run of punctuation or space one
// space, so "Amélie" is "amelie".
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

// parseBlocks reads a film page's subtitle blocks: one candidate per block
// of one part whose label maps to an asked tag, its Release the <b> text's
// parenthesised part, "" when it names none. A block of several parts is a
// subtitle split per disc, and an item has one video.
func parseBlocks(page string, langs []language.Tag, titles []string) []provider.Candidate {
	var out []provider.Candidate
	for _, m := range blockRe.FindAllStringSubmatch(page, -1) {
		tag, ok := languages.Tag(strings.ToLower(html.UnescapeString(m[2])))
		if !ok || !slices.Contains(langs, tag) {
			continue
		}
		if p := partsRe.FindStringSubmatch(m[3]); p != nil {
			if n, _ := strconv.Atoi(p[1]); n > 1 {
				continue
			}
		}
		var release string
		if b := boldRe.FindStringSubmatch(m[3]); b != nil {
			text := strings.Join(strings.Fields(html.UnescapeString(b[1])), " ")
			if r := releaseRe.FindStringSubmatch(text); r != nil {
				release = strings.TrimSpace(r[1])
			}
		}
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
