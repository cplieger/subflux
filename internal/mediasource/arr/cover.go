package arr

import (
	"bytes"
	"io"

	"github.com/cplieger/arrapi/v4"
)

// PosterFile names a poster 500 pixels high, or a wide picture of 360, some 50 KB each.
// An app that has no copy of that size answers the original, which can have some MB.
func PosterFile(wide bool) string {
	if wide {
		return "fanart-360.jpg"
	}
	return "poster-500.jpg"
}

// MaxPosterBytes bounds one poster; a larger one is refused, never cut.
const MaxPosterBytes = 8 << 20

// Poster is a MediaCover answer as the adapter's Poster returns it, err
// through Classify.
func Poster(c arrapi.Cover, found bool, err error) (body io.ReadCloser, contentType string, ok bool, _ error) {
	if err != nil {
		return nil, "", false, Classify(err)
	}
	if !found {
		return nil, "", false, nil
	}
	return io.NopCloser(bytes.NewReader(c.Data)), c.ContentType, true, nil
}
