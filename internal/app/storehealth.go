package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
)

// healthTick is how often what the libraries know is asked.
const healthTick = 30 * time.Second

// watchHealth calls each on each tick until ctx ends. One that fails has said nothing new.
func watchHealth(ctx context.Context, each ...func(context.Context) error) error {
	t := time.NewTicker(healthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		for _, look := range each {
			if err := look(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("status.condition.unread", "detail", "could not read whether something is wrong, so the status keeps what it said before", "error", errtext.Line(err), "", errtext.Detail(err))
			}
		}
	}
}

// storeHealth says what is wrong with the two databases, as each of read tells. One that
// cannot tell everything says what it knows, and the rest stays as it was.
func storeHealth(st *status.Store, read ...func(context.Context) (sqlitestore.State, error)) func(context.Context) error {
	return func(ctx context.Context) error {
		var all []health.Condition
		var unasked []string
		var errs error
		for _, state := range read {
			s, err := state(ctx)
			all, unasked, errs = append(all, s.Conditions...), append(unasked, s.Unasked...), errors.Join(errs, err)
		}
		st.Take(sqlitestore.ConditionCodes(), all, unasked...)
		return errs
	}
}

// signInHealth says what an admin has to know about the login service, from read.
func signInHealth(st *status.Store, read func(context.Context) ([]health.Condition, error)) func(context.Context) error {
	return func(ctx context.Context) error {
		active, err := read(ctx)
		if err == nil {
			st.Take(accesswire.ConditionCodes(), active)
		}
		return err
	}
}

// logConditions writes each condition of st that begins, changes or ends into the log.
func logConditions(ctx context.Context, st *status.Store) error {
	said, err := health.NewConditionLog(status.Codes, health.ConditionLogOptions{Detail: status.Detail})
	if err != nil {
		return errtext.Errorf("could not log what is wrong: %w", err)
	}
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
