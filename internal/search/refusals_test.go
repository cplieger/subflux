package search_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/search"
)

// TestRefusals: every word of a try is in the list the API gives.
func TestRefusals(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "attempt.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	words := 0
	ast.Inspect(file, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok || !strings.HasPrefix(v.Names[0].Name, "Refusal") {
			return true
		}
		word, err := strconv.Unquote(v.Values[0].(*ast.BasicLit).Value)
		if words++; err != nil || !slices.Contains(search.Refusals(), word) {
			t.Errorf("%s = %q is not in the list", v.Names[0].Name, word)
		}
		return true
	})
	if words != len(search.Refusals()) {
		t.Errorf("%d words, and %d in the list", words, len(search.Refusals()))
	}
}
