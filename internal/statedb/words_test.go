package statedb

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

func TestStoreErrorsInOwnWords(t *testing.T) {
	t.Parallel()
	t.Run("a write", func(t *testing.T) {
		s := faultyStore(t, syscall.ENOSPC)
		err := s.write(markFailing(t.Context()), "put cursor", s.db.update, putCursor(s, "a"))
		if got, want := errtext.Line(err), "the store write did not commit: no space left on device"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
		if got, want := errtext.Line(fmt.Errorf("MARKER: %w", err)), "the store write did not commit: no space left on device"; got != want {
			t.Errorf("Line of a caller's wrap = %q, want %q", got, want)
		}
		if h := s.WriteHealth(); !h.Failing() || h.Failures != 1 {
			t.Errorf("WriteHealth = %+v; want failing after 1 failure", h)
		}
	})
	t.Run("a corrupt row", func(t *testing.T) {
		_, _, err := parseRootSubject(bolttable.Subject{bolttable.SyntheticPrefix})
		if got, want := errtext.Line(err), "a stored row does not decode: a change subject of 1 bytes"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%v does not match ErrCorrupt", err)
		}
	})
	t.Run("a read", func(t *testing.T) {
		s := newStore(t)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		_, _, err := s.CredentialDisable(t.Context(), "MARKER")
		if got, want := errtext.Line(err), "could not read the credential-disable record: the store is closed"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
	})
	t.Run("a unique index conflict", func(t *testing.T) {
		_, a := newAccounts(t)
		mustCreateUser(t, a, "ada")
		err := a.CreateUser(t.Context(), &access.User{Username: "ada"})
		if got, want := errtext.Line(err), "the username is taken: a unique index conflict"; got != want || !errors.Is(err, account.ErrUsernameTaken) {
			t.Errorf("Line = %q, want %q matching ErrUsernameTaken", got, want)
		}
	})
	t.Run("a placement check", func(t *testing.T) {
		path := tempPath(t)
		s, _ := libraryStore(t, path, "sonarr")
		k, inst := showEpisode(t, s, "sonarr", epPath)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.ReplaceAll(b, []byte(`"title":"Series 73"`), []byte(`"title":9Series 73"`)), 0o600); err != nil {
			t.Fatal(err)
		}
		s = mustOpen(t, path, productionConfig())
		err = s.BeginDeliver(t.Context(), videoOf(t, s, inst), pendingDeliver(t, inst, managedName, 1, k))
		if got := errtext.Line(err); !strings.HasSuffix(got, ": a stored row does not decode") {
			t.Errorf("Line = %q, want it to end in the corrupt row's words", got)
		}
	})
	t.Run("a held lock", func(t *testing.T) {
		path := tempPath(t)
		lock, err := bolttable.LockPath(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lock.Release() }()
		cfg := productionConfig()
		cfg.opts.LockWait = 0
		_, err = open(path, &cfg)
		if got, want := errtext.Line(err), "the state store is held by another process: the store file is locked"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
	})
	t.Run("a file that does not open", func(t *testing.T) {
		path := tempPath(t)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := Open(path)
		got := errtext.Line(err)
		if !strings.HasPrefix(got, "could not open the state store: ") || strings.Contains(got, filepath.Dir(path)) {
			t.Errorf("Line = %q, want the open's words with no path", got)
		}
		if err != nil && strings.Contains(err.Error(), filepath.Dir(path)) {
			t.Errorf("Error() = %q, want no path", err)
		}
	})
	t.Run("stored work that does not decode", func(t *testing.T) {
		path := tempPath(t)
		s := mustOpen(t, path, productionConfig())
		putInstances(t, s, 1)
		enqueueWork(t, s, Scan, 1)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cause := []byte(`"cause":` + strconv.Itoa(int(Scan)) + `}`)
		if !bytes.Contains(b, cause) {
			t.Fatalf("the store file holds no work row %s", cause)
		}
		if err := os.WriteFile(path, bytes.ReplaceAll(b, cause, []byte(`"cause":9}`)), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = Open(path)
		got := errtext.Line(err)
		if !errors.Is(err, ErrCorrupt) || !strings.HasPrefix(got, "could not read the stored work of the state store: ") || strings.Contains(got, filepath.Dir(path)) {
			t.Errorf("Line = %q, want the stored work's corrupt-row words with no path", got)
		}
		if err != nil && strings.Contains(err.Error(), filepath.Dir(path)) {
			t.Errorf("Error() = %q, want no path", err)
		}
	})
}

// TestNoBareStoreSentinelOperand holds statedb's own errtext.Errorf calls
// to errCorrupt: a bare bolttable sentinel operand renders as its Go type,
// since Errorf renders its operands when it builds the Sentence.
func TestNoBareStoreSentinelOperand(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isSelector(call.Fun, "errtext", "Errorf") {
				return true
			}
			for _, arg := range call.Args {
				if id, ok := arg.(*ast.Ident); ok && (id.Name == "ErrCorrupt" || id.Name == "ErrCommit") || isSelector(arg, "bolttable", "") {
					t.Errorf("%s: a bare store sentinel is an errtext.Errorf operand", fset.Position(arg.Pos()))
				}
				if isSelector(arg, "account", "") || isSelector(arg, "access", "") {
					t.Errorf("%s: a bare access sentinel is an errtext.Errorf operand", fset.Position(arg.Pos()))
				}
			}
			return true
		})
	}
}

// isSelector is whether e is pkg.name, or any pkg.Err name when name is "".
func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok || x.Name != pkg {
		return false
	}
	if name == "" {
		return strings.HasPrefix(sel.Sel.Name, "Err")
	}
	return sel.Sel.Name == name
}
