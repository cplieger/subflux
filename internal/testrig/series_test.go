package testrig

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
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
