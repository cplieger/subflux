package statedb

import (
	"strconv"

	"github.com/cplieger/subflux/internal/errtext"
)

// InstanceID names one video file's instance. Zero is invalid.
type InstanceID uint64

// String is the canonical base-10 text ParseInstanceID reads.
func (id InstanceID) String() string { return strconv.FormatUint(uint64(id), 10) }

var errInstanceID = errtext.New("an instance id is a non-zero decimal with no sign, space or leading zero")

// ParseInstanceID is String's inverse for a non-zero id, refusing every other
// spelling: a sign, a space, a leading zero, a base prefix, a value past
// 2^64-1.
func ParseInstanceID(s string) (InstanceID, error) {
	if s == "" || s[0] < '1' || s[0] > '9' {
		return 0, errInstanceID
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errInstanceID
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errInstanceID
	}
	return InstanceID(v), nil
}

// MarshalText refuses the zero id, which ParseInstanceID would refuse.
func (id InstanceID) MarshalText() ([]byte, error) {
	if id == 0 {
		return nil, errInstanceID
	}
	return []byte(id.String()), nil
}

// UnmarshalText reads what ParseInstanceID reads, leaving id unchanged on a
// refusal.
func (id *InstanceID) UnmarshalText(b []byte) error {
	v, err := ParseInstanceID(string(b))
	if err != nil {
		return err
	}
	*id = v
	return nil
}
