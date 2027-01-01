package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// TestStoreHealth: what either database says is in the status on the next tick, and goes
// with the next that no longer says so. What a database cannot tell stays as it was.
func TestStoreHealth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st, err := status.New(t.Context(), statustest.NewMemPersister())
		if err != nil {
			t.Fatal(err)
		}
		m := conditionMetrics(t, st)
		since := time.Now().UTC().Truncate(time.Second)
		is := func(code, file string) sqlitestore.State {
			return sqlitestore.State{Conditions: []health.Condition{{Code: code, ID: file, Level: health.LevelProblem, Since: since}}}
		}
		var library, accounts sqlitestore.State
		var unread error
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			_ = watchHealth(ctx, storeHealth(st,
				func(context.Context) (sqlitestore.State, error) { return library, unread },
				func(context.Context) (sqlitestore.State, error) { return accounts, nil }))
		}()
		tick := func(what string, want ...string) {
			t.Helper()
			time.Sleep(healthTick)
			synctest.Wait()
			active, _ := st.Conditions()
			var got []string
			for _, c := range active {
				got = append(got, c.Code+" "+c.ID)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: %q, want %q", what, got, want)
			}
		}
		synctest.Wait()
		tick("all is well")
		library = is(sqlitestore.CondFailing, "subflux")
		tick("the library takes no save", "store_saves_failing subflux")
		if got, want := conditionLines(m), `subflux_condition{code="store_saves_failing",id="subflux"} 1`; !slices.Contains(got, want) {
			t.Errorf("%q lacks %s", got, want)
		}
		if active, _ := st.Conditions(); !active[0].Since.Equal(since) {
			t.Errorf("since %v, want what the library says, %v", active[0].Since, since)
		}
		accounts = is(sqlitestore.CondFailing, "accounts")
		tick("nor do the accounts", "store_saves_failing accounts", "store_saves_failing subflux")
		library, accounts = is(sqlitestore.CondGone, "subflux"), sqlitestore.State{}
		library.Unasked, unread = []string{sqlitestore.CondFailing}, errors.New("the folder is gone")
		tick("the folder has gone, and nobody can ask", "store_gone subflux", "store_saves_failing accounts", "store_saves_failing subflux")
		library, unread = sqlitestore.State{}, nil
		tick("all is well again")
	})
}

// TestSignInHealth: while nobody can tell how the login service is, the status stays.
func TestSignInHealth(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	code := accesswire.ConditionCodes()[0]
	said, unread := []health.Condition{{Code: code.Name, Level: code.Level, Since: time.Now()}}, error(nil)
	look := signInHealth(st, func(context.Context) ([]health.Condition, error) { return said, unread })
	for _, c := range []struct {
		what  string
		said  []health.Condition
		fails error
		want  int
	}{{"it is silent", said, nil, 1}, {"nobody can tell", nil, errors.New("unread"), 1}, {"it answers", nil, nil, 0}} {
		said, unread = c.said, c.fails
		if err := look(t.Context()); !errors.Is(err, c.fails) {
			t.Errorf("%s: %v", c.what, err)
		}
		if active, _ := st.Conditions(); len(active) != c.want {
			t.Errorf("%s: %+v, want %d", c.what, active, c.want)
		}
	}
}

// TestConditionLog: a condition is in the log once when it begins and once when it ends,
// with what it means.
func TestConditionLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := capture.Default(t)
		st, err := status.New(t.Context(), statustest.NewMemPersister())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _ = logConditions(ctx, st) }()
		synctest.Wait()
		for _, on := range []bool{true, true, false} {
			st.Report(status.CodeAdminSocket, "", on, nil)
			synctest.Wait()
		}
		cancel()
		synctest.Wait()
		if b, e := rec.CountLevel(slog.LevelWarn, "condition.state.began")+rec.CountLevel(slog.LevelError, "condition.state.began"), rec.CountLevel(slog.LevelInfo, "condition.state.ended"); b != 1 || e != 1 {
			t.Errorf("%d begins and %d ends, want one of each: %q", b, e, rec.Messages())
		}
	})
}
