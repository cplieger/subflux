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

// packagePrefix is a text opening with a Go identifier, or a dotted path
// of them, and a colon: "statedb: ", "scan.Run: ".
var packagePrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*: `)

// logName is the name of a log line, <area>.<object>.<event>.
var logName = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*(\.[a-z0-9]+(_[a-z0-9]+)*){2}$`)

// accountEvents opens the names of the lines for the accounts, whose rest is the kind of
// access's event, a closed list of two words such as "login.failure".
const accountEvents = "auth."

// TestLines holds every line subflux writes to one form. The message of a slog call, and
// what a caller gives a function that logs under it, is a constant name, but for the
// account events. No constant text or format given to errtext.New, Errorf or Say opens
// with a package prefix.
func TestLines(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	keep := func(p exported) bool {
		return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux")
	}
	if problems := lineCheck(t, pkgs, keep); len(problems) > 0 {
		slices.Sort(problems)
		t.Errorf("%d lines have another form. A log line is a name such as \"scan.pass.failed\", with the sentence for a person in the field detail. A text of errtext has no prefix and says what failed, as in \"the account store failed; the store is closed\":\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// TestLinesChecker pins the checker on a package that breaks each rule in each place it
// reads.
func TestLinesChecker(t *testing.T) {
	pkgs := goListExport(t, absDir(t, "testdata/lines"), ".")
	keep := func(p exported) bool { return strings.HasSuffix(p.ImportPath, "/testdata/lines") }
	want := []string{
		`lines.go:19: the message "the scan started" is no name`,
		`lines.go:20: the message "scan.stalled" is no name`,
		`lines.go:21: the message "store closed" is no name`,
		`lines.go:22: the message logf's msg "scan.Pass.started" is no name`,
		`lines.go:23: the message is put together when it is written`,
		`lines.go:24: the message note's name "rescan" is no name`,
		`lines.go:26: the errtext.New text "statedb: the store is closed" opens with the prefix "statedb: "`,
		`lines.go:27: the errtext.Errorf text "arr: %w" opens with the prefix "arr: "`,
		`lines.go:28: the errtext.Say text "adminsock: refused" opens with the prefix "adminsock: "`,
	}
	got := lineCheck(t, pkgs, keep)
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// lineCheck is the lines of another form in pkgs' kept packages. A first pass finds the
// carriers: the string parameters each function logs under. The second checks what
// callers pass for them. It follows one call level: a function that hands such a
// parameter on to another carrier is reported.
func lineCheck(t *testing.T, pkgs []exported, keep func(exported) bool) []string {
	t.Helper()
	carriers := map[string][]int{}
	typeChecked(t, pkgs, keep, func(_ *token.FileSet, f *ast.File, info *types.Info) []string {
		findCarriers(f, info, carriers)
		return nil
	})
	return typeChecked(t, pkgs, keep, func(fset *token.FileSet, f *ast.File, info *types.Info) []string {
		return lineProblems(fset, f, info, carriers)
	})
}

// msgParams calls visit with the message of call, a call of log/slog.
func msgParams(call *ast.CallExpr, info *types.Info, visit func(ast.Expr)) {
	sig, ok := info.Types[call.Fun].Type.(*types.Signature)
	if fn := calleeFunc(call, info); !ok || fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "log/slog" {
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
// of each string parameter it logs under.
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
			if b, ok := p.Type().(*types.Basic); ok && b.Kind() == types.String && (!sig.Variadic() || i < sig.Params().Len()-1) {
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

// lineProblems is what breaks a rule of TestLines in f.
func lineProblems(fset *token.FileSet, f *ast.File, info *types.Info, carriers map[string][]int) []string {
	var problems []string
	report := func(at ast.Expr, format string, a ...any) {
		pos := fset.Position(at.Pos())
		problems = append(problems, fmt.Sprintf("%s:%d: the ", pos.Filename, pos.Line)+fmt.Sprintf(format, a...))
	}
	text := func(x ast.Expr) (string, bool) {
		if v := info.Types[x].Value; v != nil && v.Kind() == constant.String {
			return constant.StringVal(v), true
		}
		return "", false
	}
	// name checks an argument that is a message; in is the function it is a parameter of.
	name := func(x ast.Expr, what string, in *types.Func) {
		if s, ok := text(x); ok {
			if !logName.MatchString(s) {
				report(x, "%s %q is no name", what, s)
			}
			return
		}
		if s, ok := text(leading(x)); ok && s == accountEvents {
			return
		}
		if id, ok := x.(*ast.Ident); ok && in != nil && passedOn(info.Uses[id], in, carriers) {
			return
		}
		report(x, "%s is put together when it is written", what)
	}
	for _, d := range f.Decls {
		var in *types.Func
		if fd, ok := d.(*ast.FuncDecl); ok {
			in, _ = info.Defs[fd.Name].(*types.Func)
		}
		ast.Inspect(d, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, fn := errtextFunc(call.Fun, info); id != nil {
				if len(call.Args) > 0 {
					if s, ok := text(call.Args[0]); ok {
						if p := packagePrefix.FindString(s); p != "" {
							report(call.Args[0], "errtext.%s text %q opens with the prefix %q", fn, s, p)
						}
					}
				}
				return true
			}
			msgParams(call, info, func(arg ast.Expr) { name(arg, "message", in) })
			if fn := calleeFunc(call, info); fn != nil {
				for _, i := range carriers[fn.FullName()] {
					if i < len(call.Args) {
						name(call.Args[i], "message "+fn.Name()+"'s "+fn.Type().(*types.Signature).Params().At(i).Name(), in)
					}
				}
			}
			return true
		})
	}
	return problems
}

// passedOn reports whether o is a parameter of in that carriers holds: then the callers
// of in are held to the name.
func passedOn(o types.Object, in *types.Func, carriers map[string][]int) bool {
	params := in.Type().(*types.Signature).Params()
	for i := range params.Len() {
		if params.At(i) == o {
			return slices.Contains(carriers[in.FullName()], i)
		}
	}
	return false
}
