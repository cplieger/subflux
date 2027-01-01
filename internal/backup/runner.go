// Package backup makes the state store's backups, one every night.
package backup

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/turn"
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
	Backups *statedb.Backups
	Status  *status.Store
	Metrics metrics
	// Settings are those in force, read once per tick.
	Settings func() backupapi.Settings
	// Zone is the time zone that the hour in Settings is in, read once per tick.
	Zone func(ctx context.Context) *time.Location
	// SetUp reports whether anybody uses subflux yet: before, there is nothing
	// to keep, and a backup is taken for the sign of somebody who did.
	SetUp  func(ctx context.Context) bool
	Logger *slog.Logger
}

// Runner makes the nightly backups; New builds it and Run drives it.
type Runner struct {
	// ask is when to look for the next backup's time again.
	ask time.Time
	d   Deps
	// zone and settings are those ask was worked out by.
	zone     string
	settings backupapi.Settings
	turn     turn.Loop
}

// makeLease is how long a backup may take.
const makeLease = 6 * time.Hour

// Late reports whether a backup hangs.
func (r *Runner) Late() bool { return r.turn.Late() }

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
	defer r.turn.Rest()
	for {
		r.turn.Next(makeLease)
		r.check(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (r *Runner) check(ctx context.Context) {
	now, set, used := time.Now().In(r.d.Zone(ctx)), r.d.Settings(), r.d.SetUp(ctx)
	on := used && set.Nightly > 0
	r.d.Metrics.SetBackupEnabled(on)
	if !used {
		return
	}
	if set != r.settings || now.Location().String() != r.zone {
		r.settings, r.zone, r.ask = set, now.Location().String(), time.Time{}
	}
	if !now.Before(r.ask) {
		due := r.d.Backups.Due(ctx, now, int(set.Hour))
		if !due.After(now) {
			r.night(ctx, on)
			due = r.d.Backups.Due(ctx, time.Now().In(now.Location()), int(set.Hour))
		}
		r.ask = now.Add(lookAgain)
		if due.After(now) && due.Before(r.ask) {
			r.ask = due
		}
	}
	last, wrong := r.d.Backups.Standing(time.Now())
	r.d.Metrics.SetBackupLastSuccess(last)
	r.report(wrong)
}

func (r *Runner) report(wrong string) {
	var facts health.Facts
	if wrong != "" {
		facts.SetText(status.FactState, health.Text(wrong))
	}
	r.d.Status.Report(status.CodeBackup, "", wrong != "", facts)
}

// night makes the backup. With the backups off it is the nightly look at the databases
// alone, whose findings the store's state holds.
func (r *Runner) night(ctx context.Context, on bool) {
	if on {
		r.make(ctx)
		return
	}
	if err := r.d.Backups.Make(ctx); err != nil && ctx.Err() == nil {
		r.d.Logger.Warn("backup.check.failed", "detail", "could not look through the databases", "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// make makes one backup and records it as a SystemOwner Backup job.
func (r *Runner) make(ctx context.Context) {
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	j, err := r.d.Status.Begin(ctx, status.Job{Kind: status.Backup, Owner: status.SystemOwner}, cancel)
	if err != nil {
		r.d.Logger.Warn("backup.job.unrecorded", "detail", "could not record the backup job; it waits", "error", errtext.Line(err), "", errtext.Detail(err))
		return
	}
	r.d.Status.Update(j.ID, func(j *status.Job) { j.State = status.Running })
	r.d.Logger.Info("backup.run.started", "job_id", string(j.ID))
	err = r.d.Backups.Make(jobCtx)
	switch {
	case err == nil:
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Succeeded })
		r.d.Logger.Info("backup.run.completed", "job_id", string(j.ID))
	case jobCtx.Err() != nil:
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Cancelled })
		r.d.Logger.Info("backup.run.cancelled", "job_id", string(j.ID))
	default:
		r.d.Metrics.IncBackupFailure()
		r.d.Status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, status.Failed, errtext.Of(err) })
		r.d.Logger.Error("backup.run.failed", "detail", "the backup failed; it is tried again in 15 minutes", "job_id", string(j.ID), "error", errtext.Line(err), "", errtext.Detail(err))
	}
}
