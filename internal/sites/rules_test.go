package sites

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestEverySiteUsesTheClientItIsGiven keeps every request to a site behind the
// checks and the pace of provider.Client: no package of a site makes a client or a
// connection of its own, and none is built with what only tests may use.
func TestEverySiteUsesTheClientItIsGiven(t *testing.T) {
	own := regexp.MustCompile(`http\.(Client\{|DefaultClient|DefaultTransport|Transport\{|Get\(|Head\(|Post\(|PostForm\()|net\.Dial|internal/dialhook"|provider/providertest"`)
	seen := 0
	err := filepath.WalkDir("../provider", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		switch filepath.ToSlash(filepath.Dir(path)) {
		case "../provider", "../provider/providertest", "../provider/internal/dialhook":
			return nil // the client itself, and its stand-in for tests
		}
		seen++
		b, err := os.ReadFile(path)
		if at := own.Find(b); at != nil {
			t.Errorf("%s uses %s", path, at)
		}
		return err
	})
	if err != nil || seen < 12 {
		t.Errorf("%d files, %v", seen, err)
	}
}
