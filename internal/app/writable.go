package app

import (
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/subflux/internal/status"
)

// writable are the checks of /healthz that subflux can write to the folders mounted for it.
// What only blinks counts from the second look on. subflux goes on meanwhile.
func writable(st *status.Store) []health.Check {
	check := func(name, reason string, codes ...string) health.Check {
		return health.Check{Name: name, Reason: reason, Signal: health.SignalFunc(func() bool {
			active, _ := st.Conditions()
			return !slices.ContainsFunc(active, func(c health.Condition) bool {
				return slices.Contains(codes, c.Code) && time.Since(c.Since) > healthTick
			})
		})}
	}
	return []health.Check{
		check("store", "nothing can be saved in a database: its disk is full, read-only or gone", sqlitestore.CondFailing, sqlitestore.CondGone, sqlitestore.CondUnknown),
		check("media", "a folder with videos cannot be read, or takes no subtitles", string(status.CodeMediaRoot), string(status.CodeMediaFolder)),
		check("backups", "the last backup could not be written", backup.CondFolderGone, backup.CondFailed),
	}
}
