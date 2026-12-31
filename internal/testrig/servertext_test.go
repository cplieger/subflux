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
	"github.com/cplieger/subflux/internal/panicguard": true, "github.com/cplieger/go/core/textsafe": true,
	"path": true, "path/filepath": true, "strings": true,
}

// TestServerTextStaysTyped pins ServerText's guarantee in the media server
// packages: server text leaves its type only through Unredacted, and never into
// a conversion to string or []byte, a call into textPackages, a concatenation,
// or a struct literal of a mediaserver type; and no value holding it is
// converted to an interface, so none reaches fmt, slog or encoding. The
// checker's fixture declares its own ServerText, so no fixture imports the
// module's packages and widens what deadset counts as used. ServerText's own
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
	const boxed = "a value holding ServerText is converted to an interface"
	want := []string{
		"bad.go:17: an Unredacted value reaches log/slog",
		"bad.go:19: ServerText converted to string",
		"bad.go:20: ServerText converted to []byte",
		"bad.go:21: an Unredacted value reaches " + errtextPath,
		"bad.go:22: an Unredacted value reaches fmt",
		"bad.go:23: an Unredacted value reaches errors",
		"bad.go:24: an Unredacted value reaches path/filepath",
		"bad.go:25: an Unredacted value is concatenated",
		"bad.go:26: an Unredacted value is in a ServerError literal",
		"bad.go:31: " + boxed, // an explicit conversion
		"bad.go:32: " + boxed, // an argument
		"bad.go:34: " + boxed, // an assignment
		"bad.go:36: " + boxed, // a declared value holding one
		"bad.go:37: " + boxed, // a slice element
		"bad.go:38: " + boxed, // a struct field
		"bad.go:39: " + boxed, // a map value
		"bad.go:40: " + boxed, // a channel send
		"bad.go:42: " + boxed, // a return value holding one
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
					if len(n.Args) == 1 && isServerText(info.Types[n.Args[0]].Type) && !isServerText(tv.Type) && !isInterface(tv.Type) {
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
				switch n.Op {
				case token.ADD:
					walk(n.X, "an Unredacted value is concatenated")
					walk(n.Y, "an Unredacted value is concatenated")
					return false
				case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
					// A comparison's result is a bool, which holds no text.
					walk(n.X, "")
					walk(n.Y, "")
					return false
				default:
					// any other operator is walked with its context below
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
	for _, at := range c.toInterface(f, info) {
		add(at, "a value holding ServerText is converted to an interface")
	}
	return problems
}

// toInterface answers each expression in f that holds a ServerText and is
// converted to an interface type: an explicit conversion, an argument, an
// assignment, a declared value, a return value, a composite-literal element
// or a channel send whose target type is an interface. A type parameter is
// not one, since a call instantiates it with the value's own type.
func (c serverTextRules) toInterface(f *ast.File, info *types.Info) []ast.Expr {
	var out []ast.Expr
	check := func(e ast.Expr, target types.Type) {
		if target != nil && isInterface(target) && c.holds(info.Types[e].Type, map[types.Type]bool{}) {
			out = append(out, e)
		}
	}
	var sigs []*types.Signature
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Recv != nil && len(n.Recv.List) == 1 && c.isServerText(info.Types[n.Recv.List[0].Type].Type) {
				return false
			}
			if fn, ok := info.Defs[n.Name].(*types.Func); ok && n.Body != nil {
				sigs = append(sigs, fn.Type().(*types.Signature))
				ast.Inspect(n.Body, visit)
				sigs = sigs[:len(sigs)-1]
			}
			return false
		case *ast.FuncLit:
			if sig, ok := info.Types[n].Type.(*types.Signature); ok {
				sigs = append(sigs, sig)
				ast.Inspect(n.Body, visit)
				sigs = sigs[:len(sigs)-1]
			}
			return false
		case *ast.CallExpr:
			if tv := info.Types[n.Fun]; tv.IsType() {
				if len(n.Args) == 1 {
					check(n.Args[0], tv.Type)
				}
				return true
			}
			sig, ok := info.Types[n.Fun].Type.(*types.Signature)
			if !ok {
				return true
			}
			for i, a := range n.Args {
				check(a, paramType(sig, i, n.Ellipsis.IsValid()))
			}
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE && len(n.Lhs) == len(n.Rhs) {
				for i, r := range n.Rhs {
					check(r, info.Types[n.Lhs[i]].Type)
				}
			}
		case *ast.ValueSpec:
			if n.Type != nil {
				for _, v := range n.Values {
					check(v, info.Types[n.Type].Type)
				}
			}
		case *ast.ReturnStmt:
			if len(sigs) > 0 && sigs[len(sigs)-1].Results().Len() == len(n.Results) {
				for i, r := range n.Results {
					check(r, sigs[len(sigs)-1].Results().At(i).Type())
				}
			}
		case *ast.SendStmt:
			if ch, ok := info.Types[n.Chan].Type.Underlying().(*types.Chan); ok {
				check(n.Value, ch.Elem())
			}
		case *ast.CompositeLit:
			c.literalTargets(n, info, check)
		}
		return true
	}
	ast.Inspect(f, visit)
	return out
}

// literalTargets checks each element of lit against the type it fills.
func (serverTextRules) literalTargets(lit *ast.CompositeLit, info *types.Info, check func(ast.Expr, types.Type)) {
	t := info.Types[lit].Type
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	for i, e := range lit.Elts {
		key, val := ast.Expr(nil), e
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			key, val = kv.Key, kv.Value
		}
		switch u := t.Underlying().(type) {
		case *types.Struct:
			if id, ok := key.(*ast.Ident); ok {
				for f := range u.Fields() {
					if f.Name() == id.Name {
						check(val, f.Type())
					}
				}
			} else if key == nil && i < u.NumFields() {
				check(val, u.Field(i).Type())
			}
		case *types.Slice:
			check(val, u.Elem())
		case *types.Array:
			check(val, u.Elem())
		case *types.Map:
			if key != nil {
				check(key, u.Key())
			}
			check(val, u.Elem())
		}
	}
}

// holds reports whether a value of type t holds a ServerText: is one, or
// has one in a field, element, key or pointee.
func (c serverTextRules) holds(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	if c.isServerText(t) {
		return true
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for f := range u.Fields() {
			if c.holds(f.Type(), seen) {
				return true
			}
		}
	case *types.Pointer:
		return c.holds(u.Elem(), seen)
	case *types.Slice:
		return c.holds(u.Elem(), seen)
	case *types.Array:
		return c.holds(u.Elem(), seen)
	case *types.Map:
		return c.holds(u.Key(), seen) || c.holds(u.Elem(), seen)
	case *types.Chan:
		return c.holds(u.Elem(), seen)
	}
	return false
}

// isInterface reports whether t is an interface type, any included, and no
// type parameter.
func isInterface(t types.Type) bool {
	if _, ok := t.(*types.TypeParam); ok {
		return false
	}
	_, ok := t.Underlying().(*types.Interface)
	return ok
}

// paramType is the type sig's i-th argument fills, the variadic element
// for one past the last fixed parameter unless the call spreads a slice.
func paramType(sig *types.Signature, i int, spread bool) types.Type {
	params := sig.Params()
	n := params.Len()
	if n == 0 {
		return nil
	}
	if sig.Variadic() && i >= n-1 {
		last := params.At(n - 1).Type()
		if spread {
			return last
		}
		if s, ok := last.Underlying().(*types.Slice); ok {
			return s.Elem()
		}
		return nil
	}
	if i < n {
		return params.At(i).Type()
	}
	return nil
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
