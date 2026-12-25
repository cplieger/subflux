package wirespec

import (
	"encoding/hex"
	"strconv"

	"github.com/cplieger/subflux/internal/mediawrite"
)

// Version is a subtitle file's tag: the If-Match value of a write and the
// version member of a read, compared byte for byte.
type Version string

// Bytes bounds a Version to FileTag's form: 16 hex characters, a dot and a
// generation of 1 to 20 digits.
func (Version) Bytes() (lo, hi int) { return 18, 37 }

// FileTag is the tag of a subtitle file in the state e names: the first 8
// bytes of its SHA-256 in lowercase hex, a dot and its generation. A content
// change or a rewrite changes it, a restart does not. A handler compares it
// with the request's tag, then hands the writer the current expectation,
// whose own check closes the race.
func FileTag(e mediawrite.Expectation) Version {
	return Version(hex.EncodeToString(e.SHA256[:8]) + "." + strconv.FormatUint(e.Generation, 10))
}
