package tvsubtitles

import (
	"bytes"
	"context"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
)

var (
	subtitleID = regexp.MustCompile(`^\d{1,9}$`)
	pieceRe    = regexp.MustCompile(`var\s+s(\d{1,2})\s*=\s*'([^'\\]*)'`)
	zipMagic   = []byte("PK\x03\x04")
)

// Fetch reads the subtitle's download page, whose script names the file in
// pieces, then GETs that file on the site; no other script is fetched.
func (a *adapter) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	tok := ref.Token()
	if !subtitleID.MatchString(tok) {
		return nil, provider.Fail(provider.Permanent, errtext.Say("not a TVsubtitles subtitle id"))
	}
	page, err := a.page(ctx, siteURL+"/download-"+tok+".html", maxPageBody)
	if err != nil {
		return nil, err
	}
	p, ok := filePath(string(page))
	if !ok {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the download page names no file under files/"))
	}
	b, err := a.page(ctx, (&url.URL{Scheme: "https", Host: host, Path: "/" + p}).String(), maxDownloadBody)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(b, zipMagic) {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the download is not a ZIP"))
	}
	return b, nil
}

// filePath joins the download page's var s1 to var sN pieces, each number
// once, into a path relative to the site's root, ok only under files/ with
// no ".." and no empty or "." segment, so a page cannot name another host
// or directory.
func filePath(page string) (string, bool) {
	type piece struct {
		text string
		n    int
	}
	ms := pieceRe.FindAllStringSubmatch(page, -1)
	ps := make([]piece, 0, len(ms))
	for _, m := range ms {
		n, _ := strconv.Atoi(m[1])
		ps = append(ps, piece{text: m[2], n: n})
	}
	slices.SortStableFunc(ps, func(a, b piece) int { return a.n - b.n })
	var b strings.Builder
	for i, p := range ps {
		if p.n != i+1 {
			return "", false
		}
		b.WriteString(p.text)
	}
	p := b.String()
	rest, ok := strings.CutPrefix(p, "files/")
	return p, ok && !strings.Contains(p, "..") && !slices.ContainsFunc(strings.Split(rest, "/"), func(seg string) bool { return seg == "" || seg == "." })
}
