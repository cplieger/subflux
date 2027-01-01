package testrig

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
)

// TestSeriesOnThePage: docs/monitoring.md lists every series the code declares, and
// none that it does not.
func TestSeriesOnThePage(t *testing.T) {
	root := filepath.Join("..", "..")
	declared := regexp.MustCompile(`measure\.New[A-Za-z]+(?:\[[^\]]*\])?\(\s*"([a-z_]+)"`)
	var code []string
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		for _, m := range declared.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "subflux" { // the registry's own name
				code = append(code, "subflux_"+m[1])
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	db := statedbtest.Open(t)
	backups, err := statedb.Config{Dir: t.TempDir(), Keys: statedbtest.Keys(t)}.Backups(t.TempDir(), func() *statedb.Store { return db })
	if err != nil {
		t.Fatal(err)
	}
	libraries := measure.NewRegistry("subflux")
	libraries.MustRegister(db.Metrics(), backups.Metrics(), (&obs.Failures{}).Metric())
	rec := httptest.NewRecorder()
	libraries.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, m := range regexp.MustCompile("(?m)^# TYPE (subflux_[a-z_]+)").FindAllStringSubmatch(rec.Body.String(), -1) {
		code = append(code, m[1])
	}
	b, err := os.ReadFile(filepath.Join(root, "docs", "monitoring.md"))
	if err != nil {
		t.Fatal(err)
	}
	var page []string
	for _, m := range regexp.MustCompile("(?m)^\\| `(subflux_[a-z_]+)").FindAllStringSubmatch(string(b), -1) {
		page = append(page, m[1])
	}
	slices.Sort(code)
	slices.Sort(page)
	if !slices.Equal(code, page) {
		t.Errorf("the page lists\n%q, the code declares\n%q", page, code)
	}
}
