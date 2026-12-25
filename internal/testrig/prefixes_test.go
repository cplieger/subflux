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
// constant text or format given to errtext.New, Errorf or Say, no constant
// given to a string parameter named msg (every slog call and every wrapper
// passing one on), no constant leading a message built with +, and no
// constant a caller gives a function for a string parameter that function
// leads a message with, opens with a package prefix.
func TestNoPackagePrefix(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	keep := func(p exported) bool {
		return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux")
	}
	if problems := prefixCheck(t, pkgs, keep); len(problems) > 0 {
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
		`prefixes.go:20: the message "scan: started" opens with the prefix "scan: "`,
		`prefixes.go:21: the message "scan.Run: stalled" opens with the prefix "scan.Run: "`,
		`prefixes.go:22: the message "store: closed" opens with the prefix "store: "`,
		`prefixes.go:23: the message "wrapper: joined" opens with the prefix "wrapper: "`,
		`prefixes.go:24: the message "scan: " opens with the prefix "scan: "`,
		`prefixes.go:25: the message part note's what "scan: rescan" opens with the prefix "scan: "`,
		`prefixes.go:27: the errtext.New text "statedb: the store is closed" opens with the prefix "statedb: "`,
		`prefixes.go:28: the errtext.Errorf text "arr: %w" opens with the prefix "arr: "`,
		`prefixes.go:29: the errtext.Say text "adminsock: refused" opens with the prefix "adminsock: "`,
	}
	got := prefixCheck(t, pkgs, keep)
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// prefixCheck is the prefixed lines of pkgs' kept packages. A first pass
// finds the carriers: each function's string parameter that leads a message
// it passes to a msg parameter; the second checks the constants callers pass
// for them. It follows one call level: a parameter a carrier passes on to
// another carrier, rather than into a message, is not followed.
func prefixCheck(t *testing.T, pkgs []exported, keep func(exported) bool) []string {
	t.Helper()
	carriers := map[string][]int{}
	typeChecked(t, pkgs, keep, func(_ *token.FileSet, f *ast.File, info *types.Info) []string {
		findCarriers(f, info, carriers)
		return nil
	})
	return typeChecked(t, pkgs, keep, func(fset *token.FileSet, f *ast.File, info *types.Info) []string {
		return prefixProblems(fset, f, info, carriers)
	})
}

// msgParams calls visit with each argument call passes to a string
// parameter named msg.
func msgParams(call *ast.CallExpr, info *types.Info, visit func(ast.Expr)) {
	sig, ok := info.Types[call.Fun].Type.(*types.Signature)
	if !ok {
		return
	}
	for i := range sig.Params().Len() {
		p := sig.Params().At(i)
		if b, ok := p.Type().(*types.Basic); ok && b.Kind() == types.String && p.Name() == "msg" && i < len(call.Args) {
			visit(call.Args[i])
		}
	}
}

// leading is the operand a message built with + opens with: x itself when
// it is no + of strings.
func leading(x ast.Expr) ast.Expr {
	for {
		switch e := x.(type) {
		case *ast.ParenExpr:
			x = e.X
		case *ast.BinaryExpr:
			if e.Op != token.ADD {
				return x
			}
			x = e.X
		default:
			return x
		}
	}
}

// calleeFunc is the named function or method call calls, nil for any other.
func calleeFunc(call *ast.CallExpr, info *types.Info) *types.Func {
	var id *ast.Ident
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	}
	if id == nil {
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	return fn
}

// findCarriers adds to carriers, by the function's full name, the position
// of each string parameter not itself named msg that leads a message the
// function passes to a msg parameter.
func findCarriers(f *ast.File, info *types.Info, carriers map[string][]int) {
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fn, ok := info.Defs[fd.Name].(*types.Func)
		if !ok {
			continue
		}
		sig := fn.Type().(*types.Signature)
		params := map[types.Object]int{}
		for i := range sig.Params().Len() {
			p := sig.Params().At(i)
			if b, ok := p.Type().(*types.Basic); ok && b.Kind() == types.String && p.Name() != "msg" && (!sig.Variadic() || i < sig.Params().Len()-1) {
				params[p] = i
			}
		}
		if len(params) == 0 {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			msgParams(call, info, func(arg ast.Expr) {
				if id, ok := leading(arg).(*ast.Ident); ok {
					if i, ok := params[info.Uses[id]]; ok && !slices.Contains(carriers[fn.FullName()], i) {
						carriers[fn.FullName()] = append(carriers[fn.FullName()], i)
					}
				}
			})
			return true
		})
	}
}

// prefixProblems is f's prefixed errtext texts, msg arguments, leading
// constants of built msg arguments and constants passed to a carrier.
func prefixProblems(fset *token.FileSet, f *ast.File, info *types.Info, carriers map[string][]int) []string {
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
		msgParams(call, info, func(arg ast.Expr) {
			if info.Types[arg].Value != nil {
				check(arg, "message")
				return
			}
			check(leading(arg), "message")
		})
		if fn := calleeFunc(call, info); fn != nil {
			for _, i := range carriers[fn.FullName()] {
				if i < len(call.Args) {
					check(call.Args[i], "message part "+fn.Name()+"'s "+fn.Type().(*types.Signature).Params().At(i).Name())
				}
			}
		}
		return true
	})
	return problems
}
