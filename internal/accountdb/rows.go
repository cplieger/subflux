package accountdb

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/cplieger/subflux/internal/errtext"
)

// Row values are private structs under JSON with every enum a uint8
// converted at the row boundary, so no other package's text codec or field
// name shapes stored bytes.

// checker is a row whose decode also checks its enums against their sets.
type checker interface{ check() error }

// rowCodec is a bolttable.Codec over encoding/json that refuses unknown
// fields, trailing data and an enum outside its set, so a stored value
// decodes to exactly one row or fails, which bolttable reports as
// ErrCorrupt. Append runs the same enum check, so a write never stores a
// row its own decode would refuse.
type rowCodec[V any, P interface {
	*V
	checker
}] struct{ version uint32 }

func (c rowCodec[V, P]) Version() uint32 { return c.version }

func (rowCodec[V, P]) Append(dst []byte, v *V) ([]byte, error) {
	if err := P(v).check(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(dst, b...), nil
}

func (rowCodec[V, P]) Decode(b []byte, v *V) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errRowTrailing
	}
	return P(v).check()
}

var (
	errRowEnum     = errtext.New("a stored value is outside its set")
	errRowTrailing = errtext.New("a stored row has trailing data")
)

func enumIn(what string, v, lo, hi uint8) error {
	if v < lo || v > hi {
		return errtext.Errorf("%w: %s %d", errRowEnum, errtext.Own(what), v)
	}
	return nil
}

// sum32 is a SHA-256 or digest in a row, stored as hex text rather than
// encoding/json's array of 32 numbers.
type sum32 [32]byte

func (s sum32) MarshalText() ([]byte, error) { return hex.AppendEncode(nil, s[:]), nil }

func (s *sum32) UnmarshalText(b []byte) error { return unhexInto(s[:], b) }

var errRowHex = errtext.New("a stored hex value has the wrong length")

func unhexInto(dst, b []byte) error {
	if hex.DecodedLen(len(b)) != len(dst) {
		return errRowHex
	}
	_, err := hex.Decode(dst, b)
	return err
}
