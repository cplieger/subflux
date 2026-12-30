package adminsock

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
)

// FingerprintText is fp as uppercase hex pairs joined by colons, the form
// browsers and openssl x509 -fingerprint -sha256 show.
func FingerprintText(fp [sha256.Size]byte) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(3*len(fp) - 1)
	for i, c := range fp {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteByte(digits[c>>4])
		b.WriteByte(digits[c&0x0f])
	}
	return b.String()
}

// errFingerprintMalformed is an ActivateRoot fingerprint not in
// FingerprintText's form.
var errFingerprintMalformed = errtext.New("the fingerprint is not 32 hex pairs joined by colons, the form admin stage-root prints")

// parseFingerprint reads s in FingerprintText's form, in either case.
func parseFingerprint(s string) ([sha256.Size]byte, error) {
	var fp [sha256.Size]byte
	if len(s) != 3*len(fp)-1 {
		return fp, errFingerprintMalformed
	}
	for i := range fp {
		if i > 0 && s[3*i-1] != ':' {
			return [sha256.Size]byte{}, errFingerprintMalformed
		}
		if _, err := hex.Decode(fp[i:i+1], []byte(s[3*i:3*i+2])); err != nil {
			return [sha256.Size]byte{}, errFingerprintMalformed
		}
	}
	return fp, nil
}
