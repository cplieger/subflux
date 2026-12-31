package statedb

import (
	"slices"
	"testing"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/subflux/internal/status"
)

// TestStandings: every state of the backups that the library knows is one of the
// condition's.
func TestStandings(t *testing.T) {
	i := slices.IndexFunc(status.Codes, func(c health.Code) bool { return c.Name == string(status.CodeBackup) })
	for _, c := range backup.ConditionCodes() {
		if s := standings[c.Name]; s == "" || !slices.Contains(status.Codes[i].Facts[0].Values, s) {
			t.Errorf("%s is told as %q", c.Name, s)
		}
	}
}
