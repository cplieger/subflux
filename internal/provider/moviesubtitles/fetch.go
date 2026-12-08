package moviesubtitles

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/cplieger/subflux/internal/provider"
)

var subtitleID = regexp.MustCompile(`^\d{1,9}$`)

// Fetch GETs the subtitle's download page, whose 302 names the file under
// /files/ on the site.
func (a *adapter) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	tok := ref.Token()
	if !subtitleID.MatchString(tok) {
		return nil, provider.Fail(provider.Permanent, "not a MovieSubtitles subtitle id")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, siteURL+"/download-"+tok+".html", http.NoBody)
	if err != nil {
		return nil, err
	}
	b, err := a.read(req, maxDownloadBody)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, provider.Fail(provider.Permanent, "the download is empty")
	}
	if strings.HasPrefix(http.DetectContentType(b), "text/html") {
		return nil, provider.Fail(provider.Permanent, "the download is an HTML page, not a file")
	}
	return b, nil
}
