package accountdb

import (
	"context"
	"errors"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
)

// guardCall is one MethodGuard call as the guard saw it.
type guardCall struct {
	before, next AuthMethodState
	stored       bool
}

// recordingGuard records each call and creates the user name in the
// transaction it is given, reading it back there, unless refuse is set.
type recordingGuard struct {
	refuse error
	name   string
	calls  []guardCall
}

func (g *recordingGuard) guard(t *testing.T) MethodGuard {
	return func(ctx context.Context, tx account.Tx, before AuthMethodState, stored bool, next AuthMethodState) error {
		g.calls = append(g.calls, guardCall{before: before, next: next, stored: stored})
		if g.refuse != nil {
			return g.refuse
		}
		if err := tx.CreateUser(ctx, &access.User{Username: g.name}); err != nil {
			return err
		}
		if _, ok, err := tx.UserByUsername(ctx, g.name); err != nil || !ok {
			t.Errorf("the guard's tx does not read the user it created: found %v, %v", ok, err)
		}
		return nil
	}
}

func methodState(password bool, issuer string) AuthMethodState {
	return AuthMethodState{
		PasswordLogin: password, OIDCIssuer: issuer, RPID: "subflux.example",
		SignIn: SignInKeys{OIDCClientID: "subflux", PasskeyOrigins: SetDigest{Count: 1, SHA256: [32]byte{1}}},
	}
}

func storedMethodState(t *testing.T, s *Store) (AuthMethodState, bool) {
	t.Helper()
	st, ok, err := MethodStateOf(t.Context(), s.Accounts())
	if err != nil {
		t.Fatalf("MethodStateOf: %v", err)
	}
	return st, ok
}

func commits(t *testing.T, s *Store) uint64 {
	t.Helper()
	st, err := s.db.db.Stats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st.Commits
}

func TestMethodStateOf(t *testing.T) {
	t.Parallel()
	s := mustOpen(t, tempPath(t), options())
	want := methodState(true, "https://idp.example")
	if err := s.Activate(t.Context(), want, func(context.Context, account.Tx, AuthMethodState, bool, AuthMethodState) error { return nil }, nothing); err != nil {
		t.Fatal(err)
	}
	t.Run("through the store", func(t *testing.T) {
		if got, ok := storedMethodState(t, s); !ok || got != want {
			t.Errorf("MethodStateOf = %+v, %v; want %+v", got, ok, want)
		}
	})
	t.Run("through its transaction", func(t *testing.T) {
		err := s.Accounts().Update(t.Context(), func(tx account.Tx) error {
			got, ok, err := MethodStateOf(t.Context(), tx)
			if err == nil && (!ok || got != want) {
				t.Errorf("MethodStateOf = %+v, %v; want %+v", got, ok, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("through another store's transaction", func(t *testing.T) {
		err := accesstest.NewMemStore().Update(t.Context(), func(tx account.Tx) error {
			_, _, err := MethodStateOf(t.Context(), tx)
			return err
		})
		if !errors.Is(err, errForeignTx) {
			t.Errorf("MethodStateOf over a MemStore tx = %v, want errForeignTx", err)
		}
	})
}

func nothing(context.Context) error { return nil }

func TestActivate(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	g := &recordingGuard{name: "boot-guard"}
	auth := methodState(true, "")
	before := commits(t, s)
	if err := s.Activate(t.Context(), auth, g.guard(t), nothing); err != nil {
		t.Fatal(err)
	}
	if got := commits(t, s) - before; got != 1 {
		t.Errorf("%d commits, want one Update", got)
	}
	if len(g.calls) != 1 || g.calls[0].stored || g.calls[0].next != auth {
		t.Errorf("guard calls %+v, want one with nothing stored", g.calls)
	}
	if st, ok := storedMethodState(t, s); !ok || st != auth {
		t.Errorf("stored %+v (found %v), want %+v", st, ok, auth)
	}
	if _, ok, err := s.Accounts().UserByUsername(t.Context(), "boot-guard"); err != nil || !ok {
		t.Errorf("the guard's user committed with the record: found %v, %v", ok, err)
	}
	t.Run("a stored row is handed to the guard", func(t *testing.T) {
		g.calls, g.name = nil, "boot-guard-2"
		next := methodState(false, "https://idp.example")
		if err := s.Activate(t.Context(), next, g.guard(t), nothing); err != nil {
			t.Fatal(err)
		}
		if len(g.calls) != 1 || !g.calls[0].stored || g.calls[0].before != auth {
			t.Errorf("guard calls %+v, want the stored row", g.calls)
		}
		auth = next
	})
	t.Run("an equal row writes nothing", func(t *testing.T) {
		g.calls = nil
		before := commits(t, s)
		if err := s.Activate(t.Context(), auth, g.guard(t), nothing); err != nil {
			t.Fatal(err)
		}
		if n := commits(t, s); n != before || len(g.calls) != 0 {
			t.Errorf("%d commits (was %d) and %d guard calls; want no commit and no guard call", n, before, len(g.calls))
		}
		if st, _ := storedMethodState(t, s); st != auth {
			t.Errorf("stored %+v, want %+v", st, auth)
		}
	})
	t.Run("a guard error writes nothing", func(t *testing.T) {
		for _, refused := range []error{errors.New("refused"), ErrCorrupt} {
			g.calls, g.refuse = nil, refused
			if err := s.Activate(t.Context(), methodState(true, "https://other.example"), g.guard(t), nothing); err != refused { //nolint:errorlint // returned as it is
				t.Fatalf("Activate = %v, want the guard's error itself", err)
			}
			if st, _ := storedMethodState(t, s); st != auth {
				t.Errorf("stored %+v after the refusal, want %+v", st, auth)
			}
		}
	})
	t.Run("a nil guard is refused", func(t *testing.T) {
		if err := s.Activate(t.Context(), auth, nil, nothing); !errors.Is(err, errNoGuard) {
			t.Errorf("Activate = %v, want errNoGuard", err)
		}
	})
	t.Run("what follows fails", func(t *testing.T) {
		g.refuse, g.name = nil, "never"
		full := errors.New("the disk is full")
		for name, next := range map[string]AuthMethodState{"with the same record": auth, "with another one": methodState(true, "https://other.example")} {
			if err := s.Activate(t.Context(), next, g.guard(t), func(context.Context) error { return full }); err != full { //nolint:errorlint // returned as it is
				t.Errorf("%s: Activate = %v, want the step's own error", name, err)
			}
			if st, _ := storedMethodState(t, s); st != auth {
				t.Errorf("%s: stored %+v, want %+v", name, st, auth)
			}
		}
		if _, ok, err := s.Accounts().UserByUsername(t.Context(), "never"); err != nil || ok {
			t.Errorf("the guard's user stays without its record: %v, %v", ok, err)
		}
	})
}
