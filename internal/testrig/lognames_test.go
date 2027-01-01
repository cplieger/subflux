package testrig

import (
	"testing"

	"github.com/cplieger/go/core/slogx/lognames"
)

// TestLogNames holds each line of the log against its list in the guide.
func TestLogNames(t *testing.T) { lognames.Check(t, "../..", "../../docs/monitoring.md") }
