package errtext_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/errtext"
)

// TestLineRefusesPackagePrefix holds a rendered line to subflux's words,
// whether its prefix is constant text or built from parts.
func TestLineRefusesPackagePrefix(t *testing.T) {
	cases := map[string]func() error{
		"a constant text":          func() error { return errtext.New("statedb: the store is closed") },
		"a dotted prefix":          func() error { return errtext.New("scan.Run: stalled") },
		"a prefix from an operand": func() error { return errtext.Errorf("%s: %w", errtext.Own("arr"), context.Canceled) },
		"under a caller's wrap":    func() error { return fmt.Errorf("MARKER: %w", errtext.New("adminsock: refused")) },
		"a join's part":            func() error { return errors.Join(errtext.New("one"), errtext.New("statedb: closed")) },
		"an error operand":         func() error { return errtext.Errorf("the scan failed: %w", errtext.New("scan: stalled")) },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "package prefix") {
					t.Errorf("Line did not refuse the prefixed line: recovered %v", r)
				}
			}()
			t.Errorf("Line = %q, want a refusal", errtext.Line(build()))
		})
	}
	for _, words := range []string{"the account store failed; the store is closed", "root r1: canceled", "invalid JSON at byte 2"} {
		if got := errtext.Line(errtext.New(words)); got != words {
			t.Errorf("Line = %q, want %q", got, words)
		}
	}
}
