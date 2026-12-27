package accountdb

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

// Key components. Every component is fixed-width or length-prefixed, its
// last included, so a prefix scan over one component never reaches a longer
// one: session s1 never prefixes s10.

// signFlip maps a signed or time value onto uint64 so big-endian byte order
// is numeric order: BypassOwner (-1) sorts before SystemOwner (0).
const signFlip = 1 << 63

func appendUint64(dst []byte, v uint64) []byte { return binary.BigEndian.AppendUint64(dst, v) }

// appendTime encodes t's UnixNano, so instants a nanosecond apart order as
// they happened across every second and the epoch.
func appendTime(dst []byte, t time.Time) []byte {
	return appendUint64(dst, uint64(t.UnixNano())^signFlip)
}

func appendText(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

// keyReader decodes components in order; the first failure sticks, so a
// caller reads every component and checks err once, at end.
type keyReader struct {
	err error
	b   []byte
}

func (r *keyReader) fail(what string) {
	if r.err == nil {
		r.err = errtext.Errorf("%w: key %s", errCorrupt, errtext.Own(what))
	}
	r.b = nil
}

func (r *keyReader) fixed(n int, what string) []byte {
	if r.err != nil || len(r.b) < n {
		r.fail(what)
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *keyReader) uint64(what string) uint64 {
	b := r.fixed(8, what)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

func (r *keyReader) text(what string) string {
	if r.err != nil {
		return ""
	}
	n, w := binary.Uvarint(r.b)
	if w <= 0 || n > uint64(len(r.b)-w) { //nolint:gosec // G115: len(r.b) >= w > 0
		r.fail(what + " length")
		return ""
	}
	r.b = r.b[w:]
	return string(r.fixed(int(n), what)) //nolint:gosec // G115: n <= len(r.b), checked above
}

// id reads a user, passkey, key or attribution ID: positive as an int64.
func (r *keyReader) id() int64 {
	v := r.uint64("id")
	if r.err == nil && (v == 0 || v > math.MaxInt64) {
		r.fail("id out of range")
	}
	return int64(v) //nolint:gosec // G115: v <= MaxInt64, checked above
}

func (r *keyReader) bool(what string) bool {
	b := r.fixed(1, what)
	if len(b) == 1 && b[0] > 1 {
		r.fail(what)
	}
	return len(b) == 1 && b[0] == 1
}

// end refuses trailing bytes, so one stored key decodes to one key value.
func (r *keyReader) end() error {
	if r.err == nil && len(r.b) != 0 {
		r.fail("trailing bytes")
	}
	return r.err
}
