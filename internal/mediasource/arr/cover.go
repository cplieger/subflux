package arr

import (
	"bytes"
	"io"

	"github.com/cplieger/arrapi/v4"
)

// MaxPosterBytes bounds one poster; a larger one is refused, never cut.
const MaxPosterBytes = 2 << 20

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
