package testrig

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// serverWord is a media server's name as a whole word: "complex" and the
// plexapi import path do not match.
var serverWord = regexp.MustCompile(`(?i)\b(plex|jellyfin|emby)\b`)

// serverNamers are the trees whose text may name a media server: each
// adapter, the calls that set one up, and this rig, whose confinement and
// retained rows name them.
var serverNamers = []string{"internal/mediaserver/plex", "internal/mediaserver/jellyfin", "internal/wirespec/connections.go", "internal/testrig"}

// TestCoreNamesNoServer refuses a media server's name in a comment or string
// literal of non-test code under internal/ outside serverNamers, so the
// shared media server code and its consumers stay neutral: a server's words
// live in its adapter.
func TestCoreNamesNoServer(t *testing.T) {
	got, err := serverNameViolations(moduleRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range got {
		t.Error(v)
	}
}

func TestCoreNamesChecker(t *testing.T) {
	got, err := serverNameViolations("testdata/corenames")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/core/core.go:3: comment names a media server",
		"internal/core/core.go:11: string names a media server",
		"internal/core/core.go:13: string names a media server",
		"internal/core/core.go:16: comment names a media server",
		"internal/mediaserver/plexish/plexish.go:3: comment names a media server",
	}
	if !slices.Equal(got, want) {
		t.Errorf("violations = %q, want %q", got, want)
	}
}

// serverNameViolations reports, as file:line, each comment and string literal
// naming a media server in the non-test .go files under root's internal/
// outside serverNamers, in the directories `./...` covers. Import paths are
// not read.
func serverNameViolations(root string) ([]string, error) {
	var out []string
	internal := filepath.Join(root, "internal")
	err := filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if slices.ContainsFunc(serverNamers, func(n string) bool { return rel == n || under(n, rel) }) {
				return fs.SkipDir
			}
			if path == internal {
				return nil
			}
			return skipDir(path, rel, d.Name())
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || ignoredName(name) || slices.Contains(serverNamers, rel) {
			return nil
		}
		vs, err := serverNamesInFile(path, rel)
		out = append(out, vs...)
		return err
	})
	return out, err
}

func serverNamesInFile(path, shown string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	type hit struct {
		pos  token.Pos
		what string
	}
	var hits []hit
	for _, g := range f.Comments {
		for _, c := range g.List {
			if serverWord.MatchString(c.Text) {
				hits = append(hits, hit{c.Pos(), "comment"})
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.BasicLit:
			if n.Kind == token.STRING && serverWord.MatchString(n.Value) {
				hits = append(hits, hit{n.Pos(), "string"})
			}
		}
		return true
	})
	slices.SortFunc(hits, func(a, b hit) int { return int(a.pos - b.pos) })
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, fmt.Sprintf("%s:%d: %s names a media server", shown, fset.Position(h.pos).Line, h.what))
	}
	return out, nil
}

// skipDir returns fs.SkipDir for a directory `./...` leaves out: testdata,
// one named with a leading "." or "_", and another module's root.
func skipDir(path, rel, name string) error {
	if rel == "." {
		return nil
	}
	if name == "testdata" || ignoredName(name) {
		return fs.SkipDir
	}
	if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
		return fs.SkipDir
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ignoredName reports a name the go command ignores (`go help packages`).
func ignoredName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}
