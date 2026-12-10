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

const mediaserverPath = "github.com/cplieger/subflux/internal/mediaserver"

// textPackages are the packages whose results a person reads: an
// Unredacted value passed to one is server text reaching an error, a log
// line or a built string. path, path/filepath and strings build text too,
// which ServerText's own methods do for it instead.
var textPackages = map[string]bool{
	errtextPath: true, "fmt": true, "errors": true, "log": true, "log/slog": true,
	"github.com/cplieger/subflux/internal/panicguard": true, "github.com/cplieger/go/textsafe": true,
	"path": true, "path/filepath": true, "strings": true,
}

// TestServerTextStaysTyped pins ServerText's guarantee in the media server
// packages: server text leaves its type only through Unredacted, and never
// into a conversion to string or []byte, a call into textPackages, a
// concatenation, or a struct literal of a mediaserver type. The checker's
// fixture declares its own ServerText, so no fixture imports the module's
// packages and widens what deadset counts as used. ServerText's own
// methods are its implementation and are not read.
func TestServerTextStaysTyped(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./internal/mediaserver/...")
	for _, v := range serverTextProblems(t, pkgs, mediaserverPath, mediaserverPath) {
		t.Error(v)
	}
}

// TestServerTextChecker pins the checker on a package that breaks each rule.
func TestServerTextChecker(t *testing.T) {
	dir := absDir(t, "testdata/servertext")
	pkgs := goListExport(t, dir, ".")
	fixture := modulePath + "/internal/testrig/testdata/servertext"
	got := serverTextProblems(t, pkgs, fixture, fixture)
	for i := range got {
		got[i] = strings.TrimPrefix(got[i], dir+string(filepath.Separator))
	}
	slices.Sort(got)
	want := []string{
		"bad.go:16: an Unredacted value reaches log/slog",
		"bad.go:18: ServerText converted to string",
		"bad.go:19: ServerText converted to []byte",
		"bad.go:20: an Unredacted value reaches " + errtextPath,
		"bad.go:21: an Unredacted value reaches fmt",
		"bad.go:22: an Unredacted value reaches errors",
		"bad.go:23: an Unredacted value reaches path/filepath",
		"bad.go:24: an Unredacted value is concatenated",
		"bad.go:25: an Unredacted value is in a ServerError literal",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// serverTextProblems type-checks each package in pkgs under prefix and
// lists each way out of the ServerText that home declares the rules refuse.
func serverTextProblems(t *testing.T, pkgs []exported, prefix, home string) []string {
	t.Helper()
	keep := func(p exported) bool { return p.ImportPath == prefix || strings.HasPrefix(p.ImportPath, prefix+"/") }
	c := serverTextRules{home: home}
	return typeChecked(t, pkgs, keep, c.fileProblems)
}

// serverTextRules checks the ServerText declared in the package home.
type serverTextRules struct{ home string }

func (c serverTextRules) fileProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	isServerText, isUnredacted := c.isServerText, c.isUnredacted
	var problems []string
	add := func(n ast.Node, format string, args ...any) {
		pos := fset.Position(n.Pos())
		problems = append(problems, fmt.Sprintf("%s:%d: ", pos.Filename, pos.Line)+fmt.Sprintf(format, args...))
	}
	var walk func(n ast.Node, ctx string)
	walk = func(n ast.Node, ctx string) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Recv != nil && len(n.Recv.List) == 1 && isServerText(info.Types[n.Recv.List[0].Type].Type) {
					return false
				}
			case *ast.CallExpr:
				if isUnredacted(n, info) {
					if ctx != "" {
						add(n, "%s", ctx)
					}
					return true
				}
				if tv := info.Types[n.Fun]; tv.IsType() {
					if len(n.Args) == 1 && isServerText(info.Types[n.Args[0]].Type) && !isServerText(tv.Type) {
						add(n, "ServerText converted to %s", types.TypeString(tv.Type, nil))
					}
					return true
				}
				// A call takes its arguments as its own: only a text
				// package's result carries them on.
				argCtx := ""
				if pkg := calleePackage(n.Fun, info); textPackages[pkg] {
					argCtx = "an Unredacted value reaches " + pkg
				}
				for _, a := range n.Args {
					walk(a, argCtx)
				}
				walk(n.Fun, ctx)
				return false
			case *ast.BinaryExpr:
				if n.Op == token.ADD {
					walk(n.X, "an Unredacted value is concatenated")
					walk(n.Y, "an Unredacted value is concatenated")
					return false
				}
			case *ast.CompositeLit:
				if named := namedOf(info.Types[n].Type); named != nil && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == c.home {
					for _, e := range n.Elts {
						walk(e, "an Unredacted value is in a "+named.Obj().Name()+" literal")
					}
					return false
				}
			}
			return true
		})
	}
	walk(f, "")
	return problems
}

// isServerText reports whether t is home's ServerText.
func (c serverTextRules) isServerText(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "ServerText" && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == c.home
}

// isUnredacted reports whether call is ServerText's Unredacted.
func (c serverTextRules) isUnredacted(call *ast.CallExpr, info *types.Info) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Unredacted" && c.isServerText(info.Types[sel.X].Type)
}

// calleePackage is the package of the function or method fun names, "" for
// any other callee.
func calleePackage(fun ast.Expr, info *types.Info) string {
	var id *ast.Ident
	switch f := fun.(type) {
	case *ast.Ident:
		id = f
	case *ast.SelectorExpr:
		id = f.Sel
	}
	if id == nil {
		return ""
	}
	if fn, ok := info.Uses[id].(*types.Func); ok && fn.Pkg() != nil {
		return fn.Pkg().Path()
	}
	return ""
}

// namedOf is t's named type, through one pointer.
func namedOf(t types.Type) *types.Named {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, _ := t.(*types.Named)
	return n
}
