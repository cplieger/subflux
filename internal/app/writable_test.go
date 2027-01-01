package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestHealthOfFolders: /healthz is red while subflux cannot write to a folder that is mounted
// for it, says which kind, and is green again with the folder. Another service that is away is
// no reason.
func TestHealthOfFolders(t *testing.T) {
	for what, c := range map[string]struct {
		code, id, says string
		level          health.Level
	}{
		"a full disk":                     {sqlitestore.CondFailing, "subflux", "nothing can be saved in a database", health.LevelProblem},
		"the data folder is gone":         {sqlitestore.CondGone, "accounts", "nothing can be saved in a database", health.LevelProblem},
		"a share with videos is away":     {string(status.CodeMediaRoot), "0a1b2c3d", "a folder with videos", health.LevelProblem},
		"a folder takes no subtitles":     {string(status.CodeMediaFolder), "", "a folder with videos", health.LevelProblem},
		"the folder of backups is away":   {backup.CondFolderGone, "", "the last backup", health.LevelProblem},
		"Sonarr is away":                  {string(status.CodeSource), "tv", "", health.LevelProblem},
		"a nightly backup is only late":   {backup.CondLate, "", "", health.LevelProblem},
		"the disk has little room left":   {sqlitestore.CondDiskLow, "subflux", "", health.LevelWarning},
		"an old backup cannot be removed": {backup.CondOldStay, "", "", health.LevelWarning},
	} {
		t.Run(what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st, err := status.New(t.Context(), statustest.NewMemPersister())
				if err != nil {
					t.Fatal(err)
				}
				healthz := health.CheckHandler(writable(st)...)
				ask := func(when, says string) {
					t.Helper()
					rec := httptest.NewRecorder()
					healthz.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
					want := http.StatusOK
					if says != "" {
						want = http.StatusServiceUnavailable
					}
					if rec.Code != want || !strings.Contains(rec.Body.String(), says) {
						t.Errorf("%s: %d %s, want %d %q", when, rec.Code, rec.Body, want, says)
					}
				}
				codes := health.Codes{{Name: c.code}}
				ask("before", "")
				st.Take(codes, []health.Condition{{Code: c.code, ID: c.id, Level: c.level, Since: time.Now()}})
				ask("at the first look", "")
				time.Sleep(healthTick + time.Second)
				ask("at the second", c.says)
				st.Take(codes, nil)
				ask("once it is over", "")
			})
		})
	}
}
