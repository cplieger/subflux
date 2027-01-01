package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	storesettings "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/turn"
)

// stored is everything a person has set up, as it is stored.
type stored struct {
	library settings.Values
	signIn  accounts.Values
	sources []statedb.SourceRow
	servers []statedb.ServerRow
	// invalid says which sections this version no longer takes.
	invalid []health.Condition
	// unconfirmed says what waits until somebody has confirmed the settings.
	unconfirmed []health.Condition
}

// secrets are the values no log line may show.
func (c *stored) secrets() []string {
	all := slices.Concat(c.library.Secrets(), c.signIn.Secrets())
	for i := range c.sources {
		all = append(all, c.sources[i].APIKey)
	}
	for i := range c.servers {
		all = append(all, c.servers[i].APIKey)
	}
	var out []string
	for _, s := range all {
		if !s.IsZero() {
			out = append(out, s.Reveal())
		}
	}
	return out
}

// read reads both databases, each in one read.
func (s *stores) read(ctx context.Context) (*stored, error) {
	c := &stored{}
	err := s.library.DB().Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		if c.library, err = s.settings.Read(ctx, tx); err != nil {
			return err
		}
		if c.sources, c.servers, err = s.library.Connections(ctx, tx); err != nil {
			return err
		}
		if c.unconfirmed, err = settingsapi.Conditions(ctx, tx); err != nil {
			return err
		}
		return addInvalid(ctx, tx, s.settings.All, &c.invalid)
	})
	if err != nil {
		return nil, errtext.Errorf("could not read the settings: %w", err)
	}
	if err := s.readSignIn(ctx, &c.signIn, &c.invalid); err != nil {
		return nil, err
	}
	return c, nil
}

// readSignIn reads the settings of the sign-in, which lie beside the accounts, and adds
// to invalid, unless it is nil, the sections nobody can read.
func (s *stores) readSignIn(ctx context.Context, into *accounts.Values, invalid *[]health.Condition) error {
	err := s.accounts.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		if *into, err = s.signIn.Read(ctx, tx); err != nil {
			return err
		}
		return addInvalid(ctx, tx, s.signIn.All, invalid)
	})
	if err != nil {
		return errtext.Errorf("could not read the settings of the sign-in: %w", err)
	}
	return nil
}

func addInvalid(ctx context.Context, tx *sqlitestore.Tx, all interface {
	Conditions(ctx context.Context, q sqlitestore.Queryer) ([]health.Condition, error)
}, to *[]health.Condition,
) error {
	if to == nil {
		return nil
	}
	wrong, err := all.Conditions(ctx, tx)
	*to = append(*to, wrong...)
	return err
}

// exposure is what other proxies or names reset; *clientaddr.Detector
// implements it.
type exposure interface{ Reset() }

// enforcer is the one place that puts in force what is stored: at the start,
// and after each save. A save never waits for it. It reads everything as it is
// at that moment, so two saves in a row are put in force once or twice and
// never in the wrong order.
type enforcer struct {
	stores   *stores
	accounts *accounts.Service
	level    *slog.LevelVar
	alerts   *status.Store
	hosts    *hostList
	proxies  *proxySet
	exposure exposure
	writer   *mediawrite.Writer
	sources  *mediaSources
	servers  *mediaServers
	engine   *engines
	now      atomic.Pointer[stored]
	wake     chan struct{}
	applied  chan struct{} // holds one after a try to put something in force
	format   slogx.Format  // the one the process logs in
	turn     turn.Loop
}

// enforceLease is how long putting the settings in force may take.
var enforceLease = 30 * time.Minute

// poke wakes run.
func (e *enforcer) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// watch wakes run at every save of settings, sources or media servers, and
// answers what ends that.
func (e *enforcer) watch() (stop func()) {
	saved := func(changes []sqlitestore.Change) {
		if !slices.ContainsFunc(changes, func(c sqlitestore.Change) bool {
			return c.Kind == statedb.ChangedConnections || strings.HasPrefix(c.Kind, "settings.")
		}) {
			return
		}
		e.poke()
	}
	one, two := e.stores.library.DB().OnSaved(saved), e.stores.accounts.OnSaved(saved)
	return func() { one(); two() }
}

// The wait before what could not be put in force is tried again, doubled each
// time.
const (
	enforceRetryFloor = time.Second
	enforceRetryMax   = 5 * time.Minute
)

// run puts what is saved in force until ctx ends, then ends the search and the
// calls to the media servers.
func (e *enforcer) run(ctx context.Context) error {
	defer e.end(ctx)
	defer e.watch()()
	again := time.NewTimer(0) // what was saved between the start's read and watch
	defer again.Stop()
	wait := enforceRetryFloor
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-again.C:
		case <-e.wake:
		}
		e.turn.Next(enforceLease)
		err := e.enforce(ctx)
		e.turn.Rest()
		select {
		case e.applied <- struct{}{}:
		default:
		}
		if err == nil || ctx.Err() != nil {
			wait = enforceRetryFloor
			continue
		}
		slog.Error("settings.apply.failed", "detail", "the settings are not all in force; subflux tries again", "retry_in", wait, "error", errtext.Line(err), "", errtext.Detail(err))
		again.Reset(wait)
		wait = min(2*wait, enforceRetryMax)
	}
}

func (e *enforcer) end(ctx context.Context) {
	e.engine.stop()
	if err := endCalls(ctx, e.servers.set.Load()); err != nil {
		slog.Warn("media_server.close.timed_out", "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// enforce puts what is stored in force. What cannot be is left as it was, and
// everything else goes on; the error names all of it.
func (e *enforcer) enforce(ctx context.Context) error {
	next, err := e.stores.read(ctx)
	if err != nil {
		return err
	}
	was := e.now.Load()
	if was == nil {
		was = &stored{}
	}
	e.level.Set(next.library.Log.SlogLevel())
	e.report(next)
	var errs []error
	try := func(what string, err error) {
		if err != nil {
			errs = append(errs, errtext.Errorf("%s: %w", errtext.Own(what), err))
		}
	}
	e.accounts.Apply(&next.signIn)
	try("the addresses", e.hosts.apply(&next.signIn.Reach))
	if e.proxies.apply(next.signIn.Reach.TrustedProxies) || !slices.Equal(was.signIn.Reach.Hosts(), next.signIn.Reach.Hosts()) {
		e.exposure.Reset()
	}
	e.writer.SetConfig(mediawrite.Config{Clean: next.library.PostProcessing})
	try("the languages", e.languages(ctx, next))
	try("the media sources", e.sources.apply(ctx, next))
	try("the media servers", e.servers.apply(ctx, next.servers))
	try("the search", e.engine.apply(ctx, &next.library))
	e.now.Store(next)
	return errors.Join(errs...)
}

// languages counts every title anew under other rules, and those of a source
// that is gone since.
func (e *enforcer) languages(ctx context.Context, next *stored) error {
	a := statedb.Activation{Languages: next.library.Languages, IgnoredCodecs: next.library.Embedded.IgnoreCodecs}
	return e.stores.library.Activate(ctx, a)
}

// report raises what a person has to look at in what is stored.
func (e *enforcer) report(next *stored) {
	if len(next.invalid) > 0 {
		sections := make([]string, len(next.invalid))
		for i := range next.invalid {
			sections[i] = next.invalid[i].ID
		}
		slog.Warn("settings.section.refused", "detail", "this version no longer takes some stored settings; what needs them is paused", "sections", strings.Join(sections, ", "))
	}
	e.alerts.Take(storesettings.ConditionCodes(), next.invalid)
	var waits health.Facts
	for _, c := range next.unconfirmed {
		waits = c.Facts
	}
	e.alerts.Report(status.CodeUnconfirmed, "", len(next.unconfirmed) > 0, waits)
	var pending health.Facts
	if f := next.library.Log.SlogFormat(); f != e.format {
		pending.SetText(status.FactLogFormat, health.Text(next.library.Log.Format))
	}
	e.alerts.Report(status.CodeRestartPending, "", len(pending) > 0, pending)
}

// backups are the settings of the backups in force.
func (e *enforcer) backups() backupapi.Settings { return e.now.Load().library.Backups }
