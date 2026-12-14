package adminsock

import (
	"crypto/sha256"
	"strings"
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
