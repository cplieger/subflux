package testrig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const errtextPath = "github.com/cplieger/subflux/internal/errtext"

// exported is the part of `go list -export -json` sentenceProblems reads.
type exported struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	ImportMap  map[string]string
	Module     *struct{ Path string }
	Standard   bool
}

// TestSentenceOperands pins errtext's guarantee at every call site: no text
// a library, a server or a file supplied reaches a Sentence unmarked. New's
// text and every format are constants, and an operand is an error (which
// renders as its Uncut text, uncapped), a constant, a number or bool (of a
// subflux type when named), an errtext.Value or an errtext.Said.
func TestSentenceOperands(t *testing.T) {
	pkgs := goListExport(t, absDir(t, moduleRoot), "./...")
	if problems := sentenceProblems(t, pkgs); len(problems) > 0 {
		slices.Sort(problems)
		t.Errorf("%d errtext call sites take unmarked operands:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// TestSentenceChecker pins the checker on a package that breaks each rule.
func TestSentenceChecker(t *testing.T) {
	pkgs := goListExport(t, absDir(t, "testdata/sentences"), ".")
	want := []string{
		"bad.go:13: errtext.New takes a non-constant text",
		"bad.go:14: errtext.Errorf takes a non-constant format",
		"bad.go:15: errtext.Errorf operand 1 is a string",
		"bad.go:16: errtext.Errorf operand 1 is a []byte",
		"bad.go:17: errtext.Errorf operand 1 is a stringer",
		"bad.go:18: errtext.Say operand 1 is a string",
		"bad.go:19: errtext.Errorf is used other than called",
	}
	got := sentenceProblems(t, pkgs)
	for i := range got {
		got[i] = filepath.Base(got[i])
	}
	slices.Sort(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// goListExport runs `go list -deps -export -json` with args in dir.
func goListExport(t *testing.T, dir string, args ...string) []exported {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"list", "-deps", "-export", "-json"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list in %s: %v\n%s", dir, err, stderr.String())
	}
	var pkgs []exported
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p exported
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs
		} else if err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
}

// sentenceProblems type-checks every subflux package in pkgs but errtext
// over the export data go list built, and lists each errtext call breaking
// TestSentenceOperands' rules.
func sentenceProblems(t *testing.T, pkgs []exported) []string {
	t.Helper()
	keep := func(p exported) bool {
		return p.Module != nil && strings.HasPrefix(p.Module.Path, "github.com/cplieger/subflux") && p.ImportPath != errtextPath
	}
	return typeChecked(t, pkgs, keep, fileProblems)
}

// typeChecked type-checks each non-standard package in pkgs that keep
// accepts, over the export data go list built, and answers what check
// reports for each of its files.
func typeChecked(t *testing.T, pkgs []exported, keep func(exported) bool, check func(*token.FileSet, *ast.File, *types.Info) []string) []string {
	t.Helper()
	exports := map[string]string{}
	for _, p := range pkgs {
		exports[p.ImportPath] = p.Export
	}
	var problems []string
	for _, p := range pkgs {
		if p.Standard || !keep(p) {
			continue
		}
		fset := token.NewFileSet()
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			if mapped, ok := p.ImportMap[path]; ok {
				path = mapped
			}
			file, ok := exports[path]
			if !ok || file == "" {
				return nil, fmt.Errorf("no export data for %s", path)
			}
			return os.Open(file)
		})
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
		if _, err := (&types.Config{Importer: imp}).Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("type-check %s: %v", p.ImportPath, err)
		}
		for _, f := range files {
			problems = append(problems, check(fset, f, info)...)
		}
	}
	return problems
}

// fileProblems is f's errtext calls breaking the rules.
func fileProblems(fset *token.FileSet, f *ast.File, info *types.Info) []string {
	var problems []string
	add := func(n ast.Node, format string, args ...any) {
		pos := fset.Position(n.Pos())
		problems = append(problems, fmt.Sprintf("%s:%d: ", pos.Filename, pos.Line)+fmt.Sprintf(format, args...))
	}
	called := map[*ast.Ident]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, name := errtextFunc(call.Fun, info)
		if id == nil {
			return true
		}
		called[id] = true
		switch name {
		case "New":
			if len(call.Args) == 1 && info.Types[call.Args[0]].Value == nil {
				add(call, "errtext.New takes a non-constant text")
			}
		case "Errorf", "Say":
			if len(call.Args) == 0 || call.Ellipsis.IsValid() {
				add(call, "errtext.%s takes a spread operand list", name)
				return true
			}
			if info.Types[call.Args[0]].Value == nil {
				add(call, "errtext.%s takes a non-constant format", name)
			}
			for i, a := range call.Args[1:] {
				if why := unmarked(info.Types[a]); why != "" {
					add(a, "errtext.%s operand %d is a %s", name, i+1, why)
				}
			}
		}
		return true
	})
	for id, obj := range info.Uses {
		if fn, ok := obj.(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == errtextPath && checked[fn.Name()] && !called[id] && fset.File(id.Pos()) == fset.File(f.Pos()) {
			add(id, "errtext.%s is used other than called", fn.Name())
		}
	}
	return problems
}

// checked is the errtext functions whose call sites the rules cover.
var checked = map[string]bool{"New": true, "Errorf": true, "Say": true}

// errtextFunc is the identifier naming a checked errtext function that fun
// calls, and its name; nil for any other call.
func errtextFunc(fun ast.Expr, info *types.Info) (*ast.Ident, string) {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return nil, ""
	}
	fn, ok := info.Uses[sel.Sel].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != errtextPath || !checked[fn.Name()] {
		return nil, ""
	}
	return sel.Sel, fn.Name()
}

// unmarked names why an operand of type tv breaks the rules; "" when it is
// an error, a constant, a number or bool (of a subflux type when named,
// whose String is subflux's), an errtext.Value or an errtext.Said.
func unmarked(tv types.TypeAndValue) string {
	if tv.Value != nil {
		return ""
	}
	errType := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	if types.Implements(tv.Type, errType) {
		return ""
	}
	if n, ok := tv.Type.(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == errtextPath && (n.Obj().Name() == "Value" || n.Obj().Name() == "Said") {
		return ""
	}
	if b, ok := tv.Type.Underlying().(*types.Basic); ok && b.Info()&(types.IsInteger|types.IsFloat|types.IsBoolean) != 0 {
		if n, named := tv.Type.(*types.Named); !named || strings.HasPrefix(n.Obj().Pkg().Path(), "github.com/cplieger/subflux/") {
			return ""
		}
		return "stringer"
	}
	switch u := tv.Type.Underlying().(type) {
	case *types.Basic:
		if u.Info()&types.IsString != 0 {
			return "string"
		}
	case *types.Slice:
		if b, ok := u.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Byte {
			return "[]byte"
		}
	}
	if types.NewMethodSet(tv.Type).Lookup(nil, "String") != nil {
		return "stringer"
	}
	return types.TypeString(tv.Type, nil)
}
