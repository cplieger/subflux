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
// taking a NativeID, a TagRef, or a value holding one, an errtext.Own of
// one, and a string conversion of one outside a named key or wire encoder,
// since a concatenated id reaches a message unmarked.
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
		"bad.go:15: fmt.Errorf operand 1 holds a native id",
		"bad.go:16: fmt.Sprintf operand 1 holds a native id",
		"bad.go:17: slog.Logger.Warn operand 2 holds a native id",
		"bad.go:18: slog.Any operand 1 holds a native id",
		"bad.go:19: errtext.Own takes a native id",
		"bad.go:19: string(...) of a native id in bad",
		"bad.go:20: string(...) of a native id in bad",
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
// holds a native id, its errtext.Own of one, and its string conversions of
// one outside stringAllowed.
func nativeIDProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	var problems []string
	add := func(n ast.Node, format string, args ...any) {
		pos := fset.Position(n.Pos())
		problems = append(problems, fmt.Sprintf("%s:%d: ", pos.Filename, pos.Line)+fmt.Sprintf(format, args...))
	}
	file := fset.Position(f.Pos()).Filename
	for _, d := range f.Decls {
		decl := declName(d)
		ast.Inspect(d, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if nativeIDString(call, info) && !stringAllowed(file, decl) {
				add(call, "string(...) of a native id in %s", decl)
			}
			if ownsNativeID(call, info) {
				add(call, "errtext.Own takes a native id")
				return true
			}
			name := printer(call.Fun, info)
			if name == "" {
				return true
			}
			for i, a := range call.Args {
				if holdsNativeID(info.Types[a].Type, 0) {
					add(a, "%s operand %d holds a native id", name, i)
				}
			}
			return true
		})
	}
	return problems
}

// stringConversions is every top-level declaration that may turn a native
// id into a plain string, by file under the module and declaration name,
// with why the string never reaches a log line or a message.
var stringConversions = map[string]string{
	"internal/mediasource/arr/tags.go ID":                 "parses the id as the integer the arr app's own API takes",
	"internal/mediasource/sourcetest/fake.go Fake.Poster": "the fake source's poster body, which tests read back",
	"internal/mediasource/sourcetest/contract.go fill":    "fixture titles and paths the fake library serves",
	"internal/scan/start.go rootScope":                    "a refetch job's dedup scope, the key its request named",
	"internal/statedb/keys.go appendNativeRef":            "store key encoding",
	"internal/statedb/codecs.go itemRefKeys":              "store key encoding",
	"internal/statedb/schema.go holdItemPrefix":           "store key encoding",
}

// stringAllowed reports whether decl in file is in stringConversions.
func stringAllowed(file, decl string) bool {
	for at := range stringConversions {
		path, name, _ := strings.Cut(at, " ")
		if name == decl && strings.HasSuffix(filepath.ToSlash(file), "/"+path) {
			return true
		}
	}
	return false
}

// declName names a top-level declaration: a function, a method as
// Type.Name, or a var, const or type declaration's first name.
func declName(d ast.Decl) string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil || len(d.Recv.List) == 0 {
			return d.Name.Name
		}
		t := d.Recv.List[0].Type
		if s, ok := t.(*ast.StarExpr); ok {
			t = s.X
		}
		if id, ok := t.(*ast.Ident); ok {
			return id.Name + "." + d.Name.Name
		}
		return d.Name.Name
	case *ast.GenDecl:
		for _, sp := range d.Specs {
			switch sp := sp.(type) {
			case *ast.ValueSpec:
				return sp.Names[0].Name
			case *ast.TypeSpec:
				return sp.Name.Name
			}
		}
	}
	return ""
}

// nativeIDString reports whether call converts a NativeID or TagRef, or a
// value of one's underlying kind, to the plain string type.
func nativeIDString(call *ast.CallExpr, info *types.Info) bool {
	if len(call.Args) != 1 || !info.Types[call.Fun].IsType() || !types.Identical(info.Types[call.Fun].Type, types.Typ[types.String]) {
		return false
	}
	return holdsNativeID(info.Types[call.Args[0]].Type, 0)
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

// nativeIDConversion is "string(...) of a native id" when call converts a
// NativeID or TagRef to a string; "" otherwise.
func nativeIDConversion(call *ast.CallExpr, info *types.Info) string {
	if len(call.Args) != 1 || !info.Types[call.Fun].IsType() {
		return ""
	}
	if b, ok := info.Types[call.Fun].Type.Underlying().(*types.Basic); !ok || b.Info()&types.IsString == 0 {
		return ""
	}
	if !holdsNativeID(info.Types[call.Args[0]].Type, 0) {
		return ""
	}
	return "string(...) of a native id"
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
