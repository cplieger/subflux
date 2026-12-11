package testrig

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// typeKey is the log attribute errtext.Type's value goes in.
const typeKey = "error_type"

// TestErrorTypeOnlyInLogs holds errtext.Type, a Go type name, to the log:
// every use is a call passed to a variadic ...any parameter (every slog call
// and every wrapper passing one on) right after the constant key
// "error_type", so the type never reaches an alert, a job cause or an API
// answer, and every log names it under the one key.
func TestErrorTypeOnlyInLogs(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	keep := func(p exported) bool {
		return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux") && p.ImportPath != errtextPath
	}
	if problems := typeChecked(t, pkgs, keep, errorTypeProblems); len(problems) > 0 {
		slices.Sort(problems)
		t.Errorf("%d uses of errtext.Type are not an %q log attribute; pass it to a log call as \"error_type\", errtext.Type(err):\n%s", len(problems), typeKey, strings.Join(problems, "\n"))
	}
}

// TestErrorTypeChecker pins the checker on a package that uses errtext.Type
// in each way it refuses.
func TestErrorTypeChecker(t *testing.T) {
	pkgs := goListExport(t, absDir(t, "testdata/errortype"), ".")
	keep := func(p exported) bool { return strings.HasSuffix(p.ImportPath, "/testdata/errortype") }
	want := []string{
		`errortype.go:14: errtext.Type is the value of the key "type", not "error_type"`,
		`errortype.go:15: errtext.Type is used outside a log call's attributes`,
		`errortype.go:16: errtext.Type is used outside a log call's attributes`,
		`errortype.go:17: errtext.Type follows no constant key; give it the key "error_type"`,
	}
	got := typeChecked(t, pkgs, keep, errorTypeProblems)
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// errorTypeProblems is f's uses of errtext.Type that are not the value of an
// "error_type" attribute in a variadic ...any argument list.
func errorTypeProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	isType := func(id *ast.Ident) bool {
		fn, ok := info.Uses[id].(*types.Func)
		return ok && fn.Pkg() != nil && fn.Pkg().Path() == errtextPath && fn.Name() == "Type"
	}
	typeIdent := func(e ast.Expr) *ast.Ident {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return nil
		}
		var id *ast.Ident
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			id = fun.Sel
		case *ast.Ident:
			id = fun
		}
		if id == nil || !isType(id) {
			return nil
		}
		return id
	}
	var problems []string
	report := func(id *ast.Ident, format string, args ...any) {
		pos := fset.Position(id.Pos())
		problems = append(problems, fmt.Sprintf("%s:%d: ", pos.Filename, pos.Line)+fmt.Sprintf(format, args...))
	}
	seen := map[*ast.Ident]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || call.Ellipsis.IsValid() {
			return true
		}
		sig, ok := info.Types[call.Fun].Type.(*types.Signature)
		if !ok || !sig.Variadic() {
			return true
		}
		last := sig.Params().At(sig.Params().Len() - 1).Type().(*types.Slice)
		if iface, ok := last.Elem().Underlying().(*types.Interface); !ok || !iface.Empty() {
			return true
		}
		first := sig.Params().Len() - 1
		for i := first; i < len(call.Args); i++ {
			id := typeIdent(call.Args[i])
			if id == nil {
				continue
			}
			seen[id] = true
			var key constant.Value
			if i > first {
				key = info.Types[call.Args[i-1]].Value
			}
			switch {
			case key == nil || key.Kind() != constant.String:
				report(id, "errtext.Type follows no constant key; give it the key %q", typeKey)
			case constant.StringVal(key) != typeKey:
				report(id, "errtext.Type is the value of the key %q, not %q", constant.StringVal(key), typeKey)
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && isType(id) && !seen[id] {
			report(id, "errtext.Type is used outside a log call's attributes")
		}
		return true
	})
	return problems
}
