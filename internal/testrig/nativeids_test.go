package testrig

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const mediasourcePath = "github.com/cplieger/subflux/internal/mediasource"

// TestNativeIDsUnprinted pins that no source-chosen id reaches a log line or
// a formatted text: a source can echo anything in an id, its credential
// included. errtext already refuses a NativeID operand as a string, and a
// NativeID logs as a fixed marker; this refuses a fmt or log/slog call
// taking a NativeID, a TagRef, or a value holding one, and an errtext.Own
// of one.
func TestNativeIDsUnprinted(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	if problems := typeChecked(t, pkgs, ownPackage, nativeIDProblems); len(problems) > 0 {
		slices.Sort(problems)
		t.Errorf("%d calls print a native id:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// ownPackage keeps subflux's own packages.
func ownPackage(p exported) bool {
	return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux")
}

// TestNativeIDChecker pins the checker on a package that breaks the rule.
func TestNativeIDChecker(t *testing.T) {
	pkgs := goListExport(t, absDir(t, "testdata/nativeids"), ".")
	want := []string{
		"bad.go:14: fmt.Errorf operand 1 holds a native id",
		"bad.go:15: fmt.Sprintf operand 1 holds a native id",
		"bad.go:16: slog.Logger.Warn operand 2 holds a native id",
		"bad.go:17: slog.Any operand 1 holds a native id",
		"bad.go:18: errtext.Own takes a native id",
	}
	var got []string
	for _, p := range typeChecked(t, pkgs, ownPackage, nativeIDProblems) {
		got = append(got, filepath.Base(p))
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// nativeIDProblems is f's fmt and log/slog calls taking an operand that
// holds a native id.
func nativeIDProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	var problems []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, name := errtextFunc(call.Fun, info); id == nil && name == "" && ownsNativeID(call, info) {
			pos := fset.Position(call.Pos())
			problems = append(problems, fmt.Sprintf("%s:%d: errtext.Own takes a native id", pos.Filename, pos.Line))
			return true
		}
		name := printer(call.Fun, info)
		if name == "" {
			return true
		}
		for i, a := range call.Args {
			if holdsNativeID(info.Types[a].Type, 0) {
				pos := fset.Position(a.Pos())
				problems = append(problems, fmt.Sprintf("%s:%d: %s operand %d holds a native id", pos.Filename, pos.Line, name, i))
			}
		}
		return true
	})
	return problems
}

// ownsNativeID reports whether call is errtext.Own over a conversion of a
// value holding a native id, which would mark the source's text as
// subflux's own.
func ownsNativeID(call *ast.CallExpr, info *types.Info) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != errtextPath || fn.Name() != "Own" {
		return false
	}
	conv, ok := call.Args[0].(*ast.CallExpr)
	return ok && len(conv.Args) == 1 && info.Types[conv.Fun].IsType() && holdsNativeID(info.Types[conv.Args[0]].Type, 0)
}

// printer names the fmt function or the log/slog function or method fun
// calls; "" for any other call.
func printer(fun ast.Expr, info *types.Info) string {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil {
		return ""
	}
	switch fn.Pkg().Path() {
	case "fmt":
		return "fmt." + fn.Name()
	case "log/slog":
		if recv := fn.Type().(*types.Signature).Recv(); recv != nil {
			t := recv.Type()
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			if n, ok := t.(*types.Named); ok {
				return "slog." + n.Obj().Name() + "." + fn.Name()
			}
		}
		return "slog." + fn.Name()
	}
	return ""
}

// holdsNativeID reports whether t is mediasource's NativeID or TagRef, or
// a pointer, slice, array or struct holding one.
func holdsNativeID(t types.Type, depth int) bool {
	if t == nil || depth > 4 {
		return false
	}
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == mediasourcePath && (n.Obj().Name() == "NativeID" || n.Obj().Name() == "TagRef") {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return holdsNativeID(u.Elem(), depth+1)
	case *types.Slice:
		return holdsNativeID(u.Elem(), depth+1)
	case *types.Array:
		return holdsNativeID(u.Elem(), depth+1)
	case *types.Struct:
		for f := range u.Fields() {
			if holdsNativeID(f.Type(), depth+1) {
				return true
			}
		}
	}
	return false
}
