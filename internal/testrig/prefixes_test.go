package testrig

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// packagePrefix is a line opening with a Go identifier, or a dotted path
// of them, and a colon: "statedb: ", "scan.Run: ".
var packagePrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*: `)

// TestNoPackagePrefix holds every line subflux writes to its own words: no
// constant text or format given to errtext.New, Errorf or Say, and no
// constant given to a string parameter named msg (every slog call and every
// wrapper passing one on), opens with a package prefix.
func TestNoPackagePrefix(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	keep := func(p exported) bool {
		return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux")
	}
	if problems := typeChecked(t, pkgs, keep, prefixProblems); len(problems) > 0 {
		slices.Sort(problems)
		t.Errorf("%d lines open with a package prefix; drop the prefix and say what failed in subflux's words, as in \"the account store failed; the store is closed\" for \"statedb: the store is closed\":\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// TestPrefixChecker pins the checker on a package that opens a line with a
// prefix in each place it reads.
func TestPrefixChecker(t *testing.T) {
	pkgs := goListExport(t, absDir(t, "testdata/prefixes"), ".")
	keep := func(p exported) bool { return strings.HasSuffix(p.ImportPath, "/testdata/prefixes") }
	want := []string{
		`prefixes.go:18: the message "scan: started" opens with the prefix "scan: "`,
		`prefixes.go:19: the message "scan.Run: stalled" opens with the prefix "scan.Run: "`,
		`prefixes.go:20: the message "store: closed" opens with the prefix "store: "`,
		`prefixes.go:21: the message "wrapper: joined" opens with the prefix "wrapper: "`,
		`prefixes.go:23: the errtext.New text "statedb: the store is closed" opens with the prefix "statedb: "`,
		`prefixes.go:24: the errtext.Errorf text "arr: %w" opens with the prefix "arr: "`,
		`prefixes.go:25: the errtext.Say text "adminsock: refused" opens with the prefix "adminsock: "`,
	}
	got := typeChecked(t, pkgs, keep, prefixProblems)
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// prefixProblems is f's prefixed errtext texts and msg arguments.
func prefixProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	var problems []string
	check := func(arg ast.Expr, what string) {
		v := info.Types[arg].Value
		if v == nil || v.Kind() != constant.String {
			return
		}
		if p := packagePrefix.FindString(constant.StringVal(v)); p != "" {
			pos := fset.Position(arg.Pos())
			problems = append(problems, fmt.Sprintf("%s:%d: the %s %q opens with the prefix %q", pos.Filename, pos.Line, what, constant.StringVal(v), p))
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, name := errtextFunc(call.Fun, info); id != nil {
			if len(call.Args) > 0 {
				check(call.Args[0], "errtext."+name+" text")
			}
			return true
		}
		sig, ok := info.Types[call.Fun].Type.(*types.Signature)
		if !ok {
			return true
		}
		for i := range sig.Params().Len() {
			p := sig.Params().At(i)
			if b, ok := p.Type().(*types.Basic); ok && b.Kind() == types.String && p.Name() == "msg" && i < len(call.Args) {
				check(call.Args[i], "message")
			}
		}
		return true
	})
	return problems
}
