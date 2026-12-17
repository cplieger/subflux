package media

import (
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// SourceID names one configured media source; ValidID is its grammar.
type SourceID string

// MaxID is the byte limit of a configured media id, a source's or a server's.
const MaxID = 32

// ValidID reports whether s is a configured media id, a media source's or a
// media server's: 1 to MaxID bytes of [a-z0-9-] that also pass health.ValidID,
// since a health condition may be named after the id. The [a-z0-9-] grammar
// is narrower than health's because the id also goes in paths, URLs and scope
// digests.
func ValidID(s string) bool {
	if s == "" || len(s) > MaxID {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return health.ValidID(s)
}

// errSourceID is the one refusal of a source id, worded as the field error the
// sources section reports at an entry's id.
var errSourceID = errtext.New("must be 1 to 32 characters of a-z, 0-9 and -, such as tv-4k")

// MarshalText refuses an id ValidID refuses, so no id is written that
// UnmarshalText would refuse.
func (id SourceID) MarshalText() ([]byte, error) {
	if !ValidID(string(id)) {
		return nil, errSourceID
	}
	return []byte(id), nil
}

// UnmarshalText refuses anything ValidID refuses, leaving id unchanged.
func (id *SourceID) UnmarshalText(b []byte) error {
	if !ValidID(string(b)) {
		return errSourceID
	}
	*id = SourceID(b)
	return nil
}
