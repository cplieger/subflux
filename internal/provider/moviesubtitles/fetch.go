package moviesubtitles

import (
	"bytes"
	"context"
	"net/http"
	"regexp"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
)

var (
	subtitleID = regexp.MustCompile(`^\d{1,9}$`)
	zipMagic   = []byte("PK\x03\x04")
)

// Fetch GETs the subtitle's download page, whose 302 names the file under
// /files/ on the site; every recorded file is a ZIP, so other bytes fail.
func (a *adapter) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	tok := ref.Token()
	if !subtitleID.MatchString(tok) {
		return nil, provider.Fail(provider.Permanent, errtext.Say("not a MovieSubtitles subtitle id"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, siteURL+"/download-"+tok+".html", http.NoBody)
	if err != nil {
		return nil, err
	}
	b, err := a.read(req, maxDownloadBody)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(b, zipMagic) {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the download is not a ZIP"))
	}
	return b, nil
}
