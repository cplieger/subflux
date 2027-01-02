package backup_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/sqlitestore"
	library "github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/settingscalls"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// rig is a runner's world inside a synctest bubble, whose clock begins at midnight
// UTC: a real store and the section the runner reads.
type rig struct {
	t       *testing.T
	backups *statedb.Backups
	st      *status.Store
	m       *measure.Registry
	logs    []*capture.Recorder
	mu      sync.Mutex
	set     backupapi.Settings
	zone    *time.Location
	calls   *backupapi.Calls
	section *settings.Section[backupapi.Settings]
	db      *statedb.Store
	dir     string
	cancel  context.CancelFunc
	done    chan error
	unused  atomic.Bool   // nobody has set subflux up
	lost    atomic.Bool   // nobody can sign in
	hangs   chan struct{} // when set, a look at the settings ends once it is closed
	run     *backup.Runner
}

func newRig(t *testing.T, set backupapi.Settings) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{t: t, m: measure.NewRegistry("subflux"), dir: filepath.Join(dir, "backups"), zone: time.UTC, section: backupapi.Section()}
	c := statedb.Config{Dir: filepath.Join(dir, "sqlite-live"), Version: "test", Keys: statedbtest.Keys(t)}
	all, err := settings.New("subflux", c.Keys, httpwire.FieldsRefused, r.section)
	if err != nil {
		t.Fatal(err)
	}
	c.KeepAll = r.lost.Load
	c.Settings, c.Accounts = []sqlitestore.Part{all.Part(), settingsapi.Part()}, []sqlitestore.Part{accessdb.Part()}
	r.db = statedbtest.OpenWith(t, c)
	if r.backups, err = c.Backups(r.dir, func() *statedb.Store { return r.db }); err != nil {
		t.Fatal(err)
	}
	r.m.MustRegister(r.backups.Metrics())
	r.calls, err = settingscalls.NewBackups(&settingscalls.Backups{
		Of: r.backups, Section: r.section, Who: func(context.Context) string { return "" }, Restart: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.save(set)
	if r.st, err = status.New(t.Context(), statustest.NewMemPersister()); err != nil {
		t.Fatal(err)
	}
	return r
}

// save saves set as a person does, and the library hears how many stay.
func (r *rig) save(set backupapi.Settings) {
	r.t.Helper()
	err := r.db.DB().Save(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := r.section.Change(ctx, tx, "somebody", func(s *backupapi.Settings) error {
			*s = set
			return nil
		})
		return err
	})
	if err == nil {
		err = r.calls.Apply(r.t.Context())
	}
	if err != nil {
		r.t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.set = set
}

func (r *rig) settings() backupapi.Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.set
}

func (r *rig) moveTo(zone *time.Location) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.zone = zone
}

func (r *rig) in(context.Context) *time.Location {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.zone
}

// start runs a runner over the rig until stop, and waits for its first check.
func (r *rig) start() {
	r.t.Helper()
	logger, rec := capture.New()
	r.logs = append(r.logs, rec)
	run := backup.New(backup.Deps{
		Backups: r.backups, Status: r.st, Settings: r.settings, Zone: r.in, Logger: logger, SetUp: func(context.Context) bool {
			if r.hangs != nil {
				<-r.hangs
			}
			return !r.unused.Load()
		},
	})
	r.run = run
	ctx, cancel := context.WithCancel(r.t.Context())
	r.cancel, r.done = cancel, make(chan error, 1)
	go func() { r.done <- run.Run(ctx) }()
	synctest.Wait()
}

func (r *rig) stop() {
	r.t.Helper()
	r.cancel()
	if err := <-r.done; err != nil {
		r.t.Errorf("Run = %v, want nil", err)
	}
}

func after(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// copies are the backups in dir, without those of the accounts.
func (r *rig) copies(dir string) int {
	made, err := filepath.Glob(filepath.Join(dir, "subflux-2*.db"))
	if err != nil {
		r.t.Fatal(err)
	}
	return len(made)
}

// wrong is the condition of the backups that stands, "" for none.
func (r *rig) wrong() string {
	snap, _ := r.st.Snapshot()
	for _, c := range snap.Conditions {
		if slices.Contains(library.ConditionCodes().Names(), c.Code) {
			return c.Code
		}
	}
	return ""
}

// figure is the first sample of name.
func (r *rig) figure(name string) float64 {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.m.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for line := range strings.Lines(rec.Body.String()) {
		if strings.HasPrefix(line, "subflux_"+name) {
			v, err := strconv.ParseFloat(strings.TrimSpace(line[strings.LastIndex(line, " "):]), 64)
			if err != nil {
				r.t.Fatal(err)
			}
			return v
		}
	}
	r.t.Fatalf("no figure %s", name)
	return 0
}

// outcomes are how the backups ended, oldest first, by the log: status keeps the
// newest job of a kind alone.
func (r *rig) outcomes() (out []status.Outcome) {
	for _, l := range r.logs {
		for _, rec := range l.Records() {
			switch {
			case strings.HasPrefix(rec.Message, "backup.run.completed"):
				out = append(out, ok)
			case strings.HasPrefix(rec.Message, "backup.run.failed"):
				out = append(out, bad)
			}
		}
	}
	return out
}

func (r *rig) want(what, wrong string, outcomes ...status.Outcome) {
	r.t.Helper()
	if got := r.outcomes(); !slices.Equal(got, outcomes) || r.wrong() != wrong {
		r.t.Errorf("%s: runs %v and state %q; want %v and %q", what, got, r.wrong(), outcomes, wrong)
	}
}

var nightly = backupapi.Settings{Hour: 2, Nightly: 7}

const ok, bad = status.Succeeded, status.Failed

func TestOneEveryNight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.start()
		r.want("the first start, with none of last night", "", ok)
		if n := r.copies(r.dir); n != 1 || r.figure("backup_last_success_timestamp_seconds") == 0 || r.figure("backup_deadline_timestamp_seconds") == 0 {
			t.Errorf("%d backups, want one, and the figures of when and of the next", n)
		}
		after(24 * time.Hour)
		r.want("a day later", "", ok, ok)
		r.stop()
		r.start()
		after(30 * time.Minute)
		r.want("a restart in between", "", ok, ok)
		hour := nightly
		hour.Hour = 4
		r.save(hour)
		after(time.Minute)
		r.want("another hour, at which yesterday has none", "", ok, ok, ok)
		r.stop()
	})
}

// TestHourOfTheZone: the hour is one of the zone that is saved, from the next minute on.
func TestHourOfTheZone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.moveTo(time.FixedZone("ahead", 60*60)) // 2:00 there is 1:00 in UTC
		r.start()
		r.want("the first start", "", ok)
		after(59 * time.Minute)
		r.want("1:59 there", "", ok)
		after(2 * time.Minute)
		r.want("2:01 there", "", ok, ok)
		r.moveTo(time.FixedZone("behind", -60*60)) // 2:00 there is 3:00 in UTC
		after(119 * time.Minute)                   // 3:00 in UTC
		r.want("another zone, at its hour", "", ok, ok, ok)
		r.stop()
	})
}

// TestNothingToKeepYet: before somebody has set subflux up no backup is made, which
// the next start would take for theirs.
func TestNothingToKeepYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.unused.Store(true)
		r.start()
		after(25 * time.Hour)
		r.want("a day with nobody in it", "")
		if n := r.copies(r.dir); n != 0 {
			t.Errorf("%d backups of nothing", n)
		}
		if due := r.figure("backup_deadline_timestamp_seconds"); due != 0 {
			t.Errorf("a backup is due by %v, which an alert would miss", due)
		}
		r.unused.Store(false)
		after(time.Minute)
		r.want("the minute somebody came", "", ok)
		r.stop()
	})
}

// TestNobodyCanSignIn: the library hears it, which then keeps every backup and writes that
// down beside the databases.
func TestNobodyCanSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.start()
		defer r.stop()
		told := func() bool {
			_, err := os.Stat(filepath.Join(filepath.Dir(r.dir), "sqlite-live", "keep-all.json"))
			return err == nil
		}
		if told() {
			t.Error("every backup stays while people can sign in")
		}
		r.lost.Store(true)
		after(time.Hour)
		if !told() {
			t.Error("old backups go while nobody can sign in")
		}
	})
}

func TestTurnedOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, backupapi.Settings{Hour: 2})
		r.start()
		after(48 * time.Hour)
		r.want("turned off", "")
		if _, err := os.Stat(r.dir); !os.IsNotExist(err) || r.figure("backup_deadline_timestamp_seconds") != 0 {
			t.Errorf("the folder is there: %v; the next backup is due by %v, want none", err, r.figure("backup_deadline_timestamp_seconds"))
		}
		r.save(nightly)
		after(time.Minute)
		r.want("turned on", "", ok)
		r.stop()
	})
}

// TestFailure: a backup that cannot be made is said and counted, tried again after
// 15 minutes, and tells nobody where the folder is.
func TestFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		if err := os.WriteFile(r.dir, nil, 0o600); err != nil { // in the place of the folder
			t.Fatal(err)
		}
		r.start()
		defer r.stop()
		r.want("no folder", library.CondFailed, bad)
		after(14 * time.Minute)
		r.want("14 minutes later", library.CondFailed, bad)
		if n := r.figure("backup_failures_total"); n != 1 || r.failures(filepath.Dir(r.dir)) != 1 {
			t.Errorf("%v failures counted, want one and one line", n)
		}
		if err := os.Remove(r.dir); err != nil {
			t.Fatal(err)
		}
		after(2 * time.Minute)
		r.want("16 minutes later, with the folder", "", bad, ok)
	})
}

// failures counts the lines of a failure, none of which, nor any job, may hold marker.
func (r *rig) failures(marker string) (n int) {
	r.t.Helper()
	for _, l := range r.logs {
		for _, rec := range l.Records() {
			line := rec.Message
			rec.Attrs(func(a slog.Attr) bool { line += " " + a.String(); return true })
			if rec.Level == slog.LevelError {
				n++
			}
			if strings.Contains(line, marker) {
				r.t.Errorf("log %q holds the backups' folder", line)
			}
		}
	}
	snap, _ := r.st.Snapshot()
	for _, j := range snap.Jobs {
		if cause := j.Cause.String(); strings.Contains(cause, marker) || j.Outcome == bad && cause == "" {
			r.t.Errorf("the job says %q, want the failure in words and no folder", cause)
		}
	}
	return n
}

// TestHungBackupIsLate: a look at the backups that never ends is late after six hours,
// and nights that go well are not.
func TestHungBackupIsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.start()
		for range 50 {
			if after(time.Hour); r.run.Late() {
				t.Fatal("late with nothing wrong")
			}
		}
		r.stop()
		r.hangs = make(chan struct{})
		r.start()
		if after(6*time.Hour - time.Minute); r.run.Late() {
			t.Error("late before six hours")
		}
		if after(2 * time.Minute); !r.run.Late() {
			t.Error("not late after six hours")
		}
		close(r.hangs)
		synctest.Wait()
		r.stop()
	})
}
