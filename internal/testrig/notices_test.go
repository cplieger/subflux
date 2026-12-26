package testrig

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// noticed is a source file THIRD_PARTY_NOTICES.md names, with what stands in
// parentheses after it when that opens with a symbol.
var noticed = regexp.MustCompile("`(internal/[^`]+)`(?: \\((`[^)]*)\\))?")

// symbol is each name of code in noticed's parentheses, a method's with its
// type before a dot.
var symbol = regexp.MustCompile("`([^`]+)`")

// TestNoticesNameRealFiles: each file the notices say holds or follows other
// people's code is there, by its bare path, and declares the symbols named.
func TestNoticesNameRealFiles(t *testing.T) {
	root := absDir(t, moduleRoot)
	text, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	names := noticed.FindAllStringSubmatch(string(text), -1)
	if len(names) == 0 {
		t.Fatal("the notices name no file")
	}
	for _, n := range names {
		at := filepath.Join(root, n[1])
		if _, err := os.Stat(at); err != nil {
			t.Errorf("%s is not in the tree", n[1])
			continue
		}
		if n[2] == "" {
			continue
		}
		has := declared(t, at)
		for _, s := range symbol.FindAllStringSubmatch(n[2], -1) {
			if !slices.Contains(has, s[1]) {
				t.Errorf("%s declares no %s", n[1], s[1])
			}
		}
	}
}

// declared are the names the Go file at path declares outside its functions,
// fields included, a method's as "Type.Method" and as "Method".
func declared(t *testing.T, path string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	add := func(ids ...*ast.Ident) {
		for _, id := range ids {
			out = append(out, id.Name)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			add(n.Name)
			if n.Recv != nil {
				on := n.Recv.List[0].Type
				if star, ok := on.(*ast.StarExpr); ok {
					on = star.X
				}
				if id, ok := on.(*ast.Ident); ok {
					out = append(out, id.Name+"."+n.Name.Name)
				}
			}
			return false
		case *ast.TypeSpec:
			add(n.Name)
		case *ast.ValueSpec:
			add(n.Names...)
		case *ast.Field:
			add(n.Names...)
		}
		return true
	})
	return out
}
