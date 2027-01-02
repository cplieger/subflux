package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// healthTick is how often what the libraries know is asked.
var healthTick = 30 * time.Second

// watchHealth calls each on each tick until ctx ends.
func watchHealth(ctx context.Context, each ...func(context.Context)) error {
	t := time.NewTicker(healthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		for _, look := range each {
			look(ctx)
		}
	}
}

// storeHealth says what is wrong with the databases, as each of read tells. What one cannot
// tell now stays as it said before.
func storeHealth(st *status.Store, read ...func(context.Context) (sqlitestore.State, error)) func(context.Context) {
	known := make([]health.LastKnown, len(read))
	return func(ctx context.Context) {
		all := make([]health.Condition, 0, len(read))
		for i, state := range read {
			s, err := state(ctx)
			if err != nil { // the database is closed, or subflux ends
				return
			}
			if s.Why != nil {
				slog.Warn("store.state.unread", "detail", "could not read how a database is", "error", errtext.Line(s.Why), "", errtext.Detail(s.Why))
			}
			all = append(all, known[i].Fill(s.Conditions, s.Unasked...)...)
		}
		st.Take(sqlitestore.ConditionCodes(), all)
	}
}

// settleLoss has store go on with nothing in the place of what is gone, once somebody has
// confirmed the settings. Whoever brings a backup back settles it with that.
func settleLoss(store *statedb.Store) func(context.Context) {
	return func(ctx context.Context) {
		if !store.Lost() {
			return
		}
		confirmed := false
		err := store.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
			confirmed, rerr = settingsapi.Confirmed(ctx, tx, settingsapi.Deletes)
			return rerr
		})
		if err == nil && confirmed {
			err = store.StartFresh(ctx)
		}
		switch {
		case err != nil && ctx.Err() == nil:
			slog.Warn("store.loss.unsettled", "detail", "could not note how to go on without the databases that are gone; subflux tries again", "error", errtext.Line(err), "", errtext.Detail(err))
		case err == nil && confirmed:
			slog.Info("store.loss.settled", "detail", "somebody has confirmed the settings, so subflux goes on with the empty databases and makes backups again")
		}
	}
}

// pauseReminder is how long the searches are halted before it counts as forgotten.
var pauseReminder = 24 * time.Hour

// pauseHealth says that the searches have been halted for long.
func pauseHealth(st *status.Store, store *statedb.Store) func(context.Context) {
	return func(ctx context.Context) {
		if since, err := store.PausedSince(ctx); err == nil {
			st.Report(status.CodeSearchesPaused, "", !since.IsZero() && time.Since(since) > pauseReminder, nil)
		}
	}
}

// signInHealth says what an admin has to know about the login service, from read. While
// nobody can tell, all of it stays as it was.
func signInHealth(st *status.Store, read func(context.Context) ([]health.Condition, error)) func(context.Context) {
	return func(ctx context.Context) {
		active, err := read(ctx)
		switch {
		case err == nil:
			st.Take(accesswire.ConditionCodes(), active)
		case ctx.Err() == nil:
			slog.Warn("auth.conditions.unread", "detail", "could not read whether the login service answers", "error", errtext.Line(err), "", errtext.Detail(err))
		}
	}
}

// newConditionLog has said what stands in st now, so its checks of /healthz count from the
// first answer on.
func newConditionLog(st *status.Store) (*health.ConditionLog, error) {
	said, err := health.NewConditionLog(status.Codes, health.ConditionLogOptions{Detail: status.Detail})
	if err != nil {
		return nil, errtext.Errorf("could not log what is wrong: %w", err)
	}
	active, _ := st.Conditions()
	said.Record(active)
	return said, nil
}

// logConditions has said log each condition of st that begins, changes or ends.
func logConditions(ctx context.Context, st *status.Store, said *health.ConditionLog) error {
	for {
		changed := st.Changed()
		active, _ := st.Conditions()
		said.Record(active)
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}

// untilStopped returns an error, which ends the program, once nobody can know
// what a database holds; the next start reads what is there.
func untilStopped(ctx context.Context, library, accounts <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return nil
	case <-library:
	case <-accounts:
	}
	return errtext.New("a database does not know what it has stored")
}
