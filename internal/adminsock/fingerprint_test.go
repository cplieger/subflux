package adminsock

import (
	"crypto/sha256"
	"testing"
)

func TestFingerprintText(t *testing.T) {
	var fp [sha256.Size]byte
	fp[0], fp[1], fp[31] = 0x0a, 0xf1, 0xff
	want := "0A:F1:" + "00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:" + "FF"
	if got := FingerprintText(fp); got != want {
		t.Errorf("FingerprintText = %q, want %q", got, want)
	}
}
