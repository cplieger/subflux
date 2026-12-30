package backup_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// gauges records what the runner sets on its metrics.
type gauges struct {
	last     time.Time
	failures int
	mu       sync.Mutex
	enabled  bool
}

func (g *gauges) SetBackupEnabled(enabled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.enabled = enabled
}

func (g *gauges) SetBackupLastSuccess(at time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last = at
}

func (g *gauges) IncBackupFailure() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failures++
}

// read answers the last success, the failures counted and whether backups are on.
func (g *gauges) read() (last time.Time, failures int, enabled bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last, g.failures, g.enabled
}

// rig is a runner's world inside a synctest bubble, whose clock begins at midnight
// UTC: a real store and the section the runner reads.
type rig struct {
	t       *testing.T
	backups *statedb.Backups
	st      *status.Store
	m       *gauges
	logs    []*capture.Recorder
	mu      sync.Mutex
	set     backupapi.Settings
	dir     string
	cancel  context.CancelFunc
	done    chan error
	unused  atomic.Bool // nobody has set subflux up
}

func newRig(t *testing.T, set backupapi.Settings) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{t: t, m: &gauges{}, dir: filepath.Join(dir, "backups"), set: set}
	c := statedb.Config{Dir: filepath.Join(dir, "sqlite-live"), Version: "test", Keys: statedbtest.Keys(t)}
	db := statedbtest.OpenWith(t, c)
	var err error
	if r.backups, err = c.Backups(r.dir, func() *statedb.Store { return db }); err != nil {
		t.Fatal(err)
	}
	if r.st, err = status.New(t.Context(), statustest.NewMemPersister()); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) save(set backupapi.Settings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.set = set
}

func (r *rig) settings() backupapi.Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.set
}

// start runs a runner over the rig until stop, and waits for its first check.
func (r *rig) start() {
	r.t.Helper()
	logger, rec := capture.New()
	r.logs = append(r.logs, rec)
	run := backup.New(backup.Deps{
		Backups: r.backups, Status: r.st, Metrics: r.m, Settings: r.settings, Logger: logger, SetUp: func(context.Context) bool { return !r.unused.Load() },
	})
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

// in are the backups in dir.
func (r *rig) in(dir string) int {
	made, err := filepath.Glob(filepath.Join(dir, "subflux-*.db"))
	if err != nil {
		r.t.Fatal(err)
	}
	return len(made)
}

// wrong is the state the condition backup holds, "" while it is not raised.
func (r *rig) wrong() string {
	snap, _ := r.st.Snapshot()
	for _, c := range snap.Conditions {
		if c.Code == string(status.CodeBackup) {
			state, _ := c.Facts.Text(status.FactState)
			return state
		}
	}
	return ""
}

// outcomes are how the backups ended, oldest first, by the log: status keeps the
// newest job of a kind alone.
func (r *rig) outcomes() (out []status.Outcome) {
	for _, l := range r.logs {
		for _, rec := range l.Records() {
			switch {
			case strings.HasPrefix(rec.Message, "the backup completed"):
				out = append(out, ok)
			case strings.HasPrefix(rec.Message, "the backup failed"):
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
		if last, _, on := r.m.read(); r.in(r.dir) != 1 || last.IsZero() || !on {
			t.Errorf("%d backups, the last %v, on %v", r.in(r.dir), last, on)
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

// TestNothingToKeepYet: before somebody has set subflux up no backup is made, which
// the next start would take for theirs.
func TestNothingToKeepYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		r.unused.Store(true)
		r.start()
		after(25 * time.Hour)
		r.want("a day with nobody in it", "")
		if n := r.in(r.dir); n != 0 {
			t.Errorf("%d backups of nothing", n)
		}
		r.unused.Store(false)
		after(time.Minute)
		r.want("the minute somebody came", "", ok)
		r.stop()
	})
}

func TestTurnedOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, backupapi.Settings{Hour: 2})
		r.start()
		after(48 * time.Hour)
		r.want("turned off", "")
		_, _, on := r.m.read()
		if _, err := os.Stat(r.dir); !os.IsNotExist(err) || on {
			t.Errorf("the folder is there: %v; the gauge says on: %v", err, on)
		}
		r.save(nightly)
		after(time.Minute)
		r.want("turned on", "", ok)
		r.stop()
	})
}

// TestFailure: a backup that cannot be made is said and counted, tried again after
// an hour, and tells nobody where the folder is.
func TestFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, nightly)
		if err := os.WriteFile(r.dir, nil, 0o600); err != nil { // in the place of the folder
			t.Fatal(err)
		}
		r.start()
		defer r.stop()
		r.want("no folder", status.StateFailed, bad)
		after(30 * time.Minute)
		r.want("half an hour later", status.StateFailed, bad)
		if _, failures, on := r.m.read(); failures != 1 || !on || r.failures(filepath.Base(filepath.Dir(r.dir))) != 1 {
			t.Errorf("%d failures counted, on %v", failures, on)
		}
		if err := os.Remove(r.dir); err != nil {
			t.Fatal(err)
		}
		after(31 * time.Minute)
		r.want("an hour later, with the folder", "", bad, ok)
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
