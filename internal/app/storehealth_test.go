package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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

// TestStoreHealth: what either database says is in the status, and goes with the next look
// that no longer says so. What one cannot tell stays as it said before.
func TestStoreHealth(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	m := conditionMetrics(t, st)
	since := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	is := func(code, file string) sqlitestore.State {
		return sqlitestore.State{Conditions: []health.Condition{{Code: code, ID: file, Level: health.LevelProblem, Since: since}}}
	}
	var library, accounts sqlitestore.State
	var closed error
	look := storeHealth(st,
		func(context.Context) (sqlitestore.State, error) { return library, closed },
		func(context.Context) (sqlitestore.State, error) { return accounts, nil })
	says := func(what string, want ...string) {
		t.Helper()
		look(t.Context())
		active, _ := st.Conditions()
		var got []string
		for _, c := range active {
			got = append(got, c.Code+" "+c.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	says("all is well")
	library = is(sqlitestore.CondFailing, "subflux")
	says("the library takes no save", "store_saves_failing subflux")
	if got, want := conditionLines(m), `subflux_condition{code="store_saves_failing",id="subflux"} 1`; !slices.Contains(got, want) {
		t.Errorf("%q lacks %s", got, want)
	}
	if active, _ := st.Conditions(); !active[0].Since.Equal(since) {
		t.Errorf("since %v, want what the library says, %v", active[0].Since, since)
	}
	accounts = is(sqlitestore.CondFailing, "accounts")
	says("nor do the accounts", "store_saves_failing accounts", "store_saves_failing subflux")
	library, accounts = is(sqlitestore.CondGone, "subflux"), sqlitestore.State{}
	library.Unasked, library.Why = []string{sqlitestore.CondFailing}, errors.New("the folder is gone")
	says("the library has gone and cannot be asked, and the accounts are well", "store_gone subflux", "store_saves_failing subflux")
	library, closed = sqlitestore.State{}, errors.New("closed")
	says("the library is closed, and nobody knows more than before", "store_gone subflux", "store_saves_failing subflux")
	closed = nil
	says("all is well again")
}

// TestLooksAgain: each look comes on each tick, and none once subflux ends.
func TestLooksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		first, second := 0, 0
		go func() {
			_ = watchHealth(ctx, func(context.Context) { first++ }, func(context.Context) { second++ })
		}()
		time.Sleep(3*healthTick + time.Second)
		cancel()
		time.Sleep(healthTick)
		synctest.Wait()
		if first != 3 || second != 3 {
			t.Errorf("%d and %d looks in three ticks", first, second)
		}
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
		look(t.Context())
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
		said, err := newConditionLog(st)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _ = logConditions(ctx, st, said) }()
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

// TestHealthOfFolders: /healthz is red while subflux cannot write to a folder that is mounted
// for it, names what is wrong, and is green again with the folder. Another service that is
// away is no reason, and neither is a folder that nobody has mounted.
func TestHealthOfFolders(t *testing.T) {
	for what, c := range map[string]struct {
		code   status.ConditionCode
		id     string
		reason health.Text
		red    bool
	}{
		"a share with videos is away": {status.CodeMediaRoot, "0a1b2c3d", status.ReasonEmpty, true},
		"a disk with videos is full":  {status.CodeMediaRoot, "0a1b2c3d", status.ReasonFull, true},
		"a folder nobody has mounted": {status.CodeMediaRoot, "0a1b2c3d", status.ReasonNotMounted, false},
		"a folder takes no subtitles": {status.CodeMediaFolder, "", "", true},
		"a database does not open":    {status.CodeStore, "", "", true},
		"Sonarr is away":              {status.CodeSource, "tv", "", false},
	} {
		t.Run(what, func(t *testing.T) {
			st, err := status.New(t.Context(), statustest.NewMemPersister())
			if err != nil {
				t.Fatal(err)
			}
			said, err := newConditionLog(st)
			if err != nil {
				t.Fatal(err)
			}
			healthz := health.CheckHandler(said.Checks()...)
			ask := func(when string, red bool) {
				t.Helper()
				active, _ := st.Conditions()
				said.Record(active)
				rec := httptest.NewRecorder()
				healthz.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
				if got := rec.Code == http.StatusServiceUnavailable; got != red || red && !strings.Contains(rec.Body.String(), `["`+string(c.code)+`: `) {
					t.Errorf("%s: %d %s, want red: %v", when, rec.Code, rec.Body, red)
				}
			}
			var facts health.Facts
			if c.reason != "" {
				facts.SetText(status.FactReason, c.reason)
			}
			ask("before", false)
			st.Report(c.code, c.id, true, facts)
			ask("while it stands", c.red)
			st.Report(c.code, c.id, false, nil)
			ask("once it is over", false)
		})
	}
}

// TestHealthBeforeTheFirstAnswer: what stands at the start is in the first answer of
// /healthz, and a mark of a library that changes on a standing condition is told.
func TestHealthBeforeTheFirstAnswer(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	away := health.Condition{Code: sqlitestore.CondGone, ID: "subflux", Level: health.LevelProblem, Since: time.Now()}
	st.Take(sqlitestore.ConditionCodes(), []health.Condition{away})
	changed := st.Changed()
	away.Unhealthy = true
	st.Take(sqlitestore.ConditionCodes(), []health.Condition{away})
	select {
	case <-changed:
	default:
		t.Error("nobody heard that the condition turns the container red now")
	}
	said, err := newConditionLog(st)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	health.CheckHandler(said.Checks()...).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), sqlitestore.CondGone) {
		t.Errorf("the first answer is %d %s, want red with %s", rec.Code, rec.Body, sqlitestore.CondGone)
	}
}

// TestErrorsCounted: a line that the running subflux logs at ERROR is in its metrics.
func TestErrorsCounted(t *testing.T) {
	b := boot(t, nil, nil)
	slog.Error("probe.line.failed")
	if got := gathered(t, b.Gather, "subflux_errors_logged_total"); got["probe.line.failed"] != 1 {
		t.Errorf("the metrics count %v, want the line once", got)
	}
}

// TestPauseReminder: searches that were halted long ago are said to be, until somebody lets
// them go on, and a short pause is not.
func TestPauseReminder(t *testing.T) {
	b := sourcesBoot(t, nil)
	look := pauseHealth(b.Status, b.Store)
	said := func() bool { look(t.Context()); return hasCondition(b.Status, status.CodeSearchesPaused) }
	if err := b.Store.Pause(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if said() {
		t.Error("a pause of a moment counts as forgotten")
	}
	was := pauseReminder
	pauseReminder = 0
	defer func() { pauseReminder = was }()
	if !eventually(said) {
		t.Error("nothing says that the searches are halted")
	}
	if err := b.Store.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if said() {
		t.Error("it stays after the searches go on")
	}
}
