package backup

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

const (
	// tick is how often Run reads the section and looks at the clock.
	tick = time.Minute
	// lookAgain is how long the folder is not read for the next backup's time,
	// which a person or a clock can change.
	lookAgain = time.Hour
)

type metrics interface {
	SetBackupEnabled(bool)
	SetBackupLastSuccess(time.Time)
	IncBackupFailure()
}

// Deps is what a Runner works over. Every field but Logger is required;
// a nil Logger is slog.Default().
type Deps struct {
	// Open answers the store's backups, which keep that many nightly ones.
	Open    func(keep int) (*statedb.Backups, error)
	Status  *status.Store
	Metrics metrics
	// Config is the backup section in force, read once per tick.
	Config func() Config
	// SetUp reports whether anybody uses subflux yet: before, there is nothing
	// to keep, and a backup is taken for the sign of somebody who did.
	SetUp  func(ctx context.Context) bool
	Logger *slog.Logger
}

// Runner makes the nightly backups; New builds it and Run drives it.
type Runner struct {
	d Deps
	// backups are those of cfg, nil while there are none: turned off, or their
	// folder could not be taken.
	backups *statedb.Backups
	cfg     Config
	// ask is when to look for the next backup's time again.
	ask time.Time
	// refused is the section whose folder could not be taken, logged once.
	refused Config
}

// New builds a Runner over d.
func New(d Deps) *Runner {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Runner{d: d}
}

// Run checks at once and then every minute whether a backup is due, and
// makes it, until ctx ends; it returns nil after the one in progress, which
// ctx's end cancels.
func (r *Runner) Run(ctx context.Context) error {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		r.check(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (r *Runner) check(ctx context.Context) {
	cfg := r.d.Config()
	on := cfg.Enabled && r.d.SetUp(ctx)
	r.d.Metrics.SetBackupEnabled(on)
	if !on {
		r.backups = nil
		r.report("")
		return
	}
	if (r.backups == nil || cfg != r.cfg) && !r.take(ctx, cfg) {
		return
	}
	if now := time.Now(); !now.Before(r.ask) {
		due := r.backups.Due(ctx, now, int(cfg.Hour))
		if !due.After(now) {
			r.make(ctx)
			due = r.backups.Due(ctx, time.Now(), int(cfg.Hour))
		}
		r.ask = now.Add(lookAgain)
		if due.After(now) && due.Before(r.ask) {
			r.ask = due
		}
	}
	last, wrong := r.backups.Standing(time.Now())
	r.d.Metrics.SetBackupLastSuccess(last)
	r.report(wrong)
}

// take puts cfg in force. A folder that cannot be taken is tried again at the next
// tick.
func (r *Runner) take(ctx context.Context, cfg Config) bool {
	b, err := r.d.Open(int(cfg.Keep))
	if err == nil {
		err = b.Place(ctx, cfg.Path)
	}
	if err != nil {
		if ctx.Err() == nil && r.refused != cfg {
			r.d.Logger.Error("no backup is made", "error", errtext.Line(err), "error_type", errtext.Type(err))
		}
		r.backups, r.refused = nil, cfg
		r.report(status.StateFolderGone)
		return false
	}
	r.backups, r.cfg, r.ask, r.refused = b, cfg, time.Time{}, Config{}
	return true
}

func (r *Runner) report(wrong string) {
	var facts health.Facts
	if wrong != "" {
		facts.SetText(status.FactState, health.Text(wrong))
	}
	r.d.Status.Report(status.CodeBackup, "", wrong != "", facts)
}

// make makes one backup and records it as a SystemOwner Backup job.
func (r *Runner) make(ctx context.Context) {
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	j, err := r.d.Status.Begin(ctx, status.Job{Kind: status.Backup, Owner: status.SystemOwner}, cancel)
	if err != nil {
		r.d.Logger.Warn("could not record the backup job; it waits", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return
	}
	r.d.Status.Update(j.ID, func(j *status.Job) { j.State = status.Running })
	r.d.Logger.Info("the backup started", "job", string(j.ID))
	err = r.backups.Make(jobCtx)
	switch {
	case err == nil:
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Succeeded })
		r.d.Logger.Info("the backup completed", "job", string(j.ID))
	case jobCtx.Err() != nil:
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Cancelled })
		r.d.Logger.Info("the backup was cancelled", "job", string(j.ID))
	default:
		r.d.Metrics.IncBackupFailure()
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, status.Failed, errtext.Of(err) })
		r.d.Logger.Error("the backup failed; it is tried again in an hour", "job", string(j.ID), "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
}
