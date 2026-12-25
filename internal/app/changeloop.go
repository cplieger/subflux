package app

import (
	"context"
	"log/slog"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
)

// changeSource is what the loop reads; *settings.Service implements it.
type changeSource interface {
	Changed() <-chan struct{}
	Snapshot() settings.Snapshot
	Diverged() bool
}

var _ changeSource = (*settings.Service)(nil)

// exposure is what a server change resets; *clientaddr.Detector implements
// it.
type exposure interface{ Reset() }

var _ exposure = (*clientaddr.Detector)(nil)

// changeLoop is settings.Service.Changed's one reader. At each wake, which
// can stand for several commits and Diverged changes, it applies the live
// snapshot and Diverged as they are then: the log level, the
// config_mode gauge, the config condition while Diverged holds,
// restart_pending (reconcileRestart) and an exposure reset when the
// server section differs from server, the one last applied (boot's, before
// run). Last it calls applied, which must not block; a nil applied is skipped.
type changeLoop struct {
	svc        changeSource
	level      *slog.LevelVar
	metrics    *obs.Metrics
	alerts     *status.Store
	exposure   exposure
	applied    func()
	server     settings.Server
	running    slogx.Format
	serverOK   bool
	bootBypass bool
}

func (l *changeLoop) run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-l.svc.Changed():
			snap := l.svc.Snapshot()
			srv, ok := snap.Server()
			if ok {
				l.level.Set(srv.LogLevel())
			}
			if ok != l.serverOK || !srv.Equal(l.server) {
				l.exposure.Reset()
				l.server, l.serverOK = srv, ok
			}
			l.metrics.SetConfigMode(modeName(snap))
			l.alerts.Report(status.CodeConfig, "", l.svc.Diverged(), nil)
			l.reconcileRestart(snap)
			if l.applied != nil {
				l.applied()
			}
		}
	}
}

// formatNames are the log_format fact's values.
var formatNames = map[slogx.Format]health.Text{slogx.JSON: "json", slogx.Text: "text"}

// reconcileRestart raises restart_pending, with a fact for each pending
// change, while snap asks for a log format other than the running handler's
// or config.yaml's auth section carries disable_auth: true with the booted
// bypass off. A booted bypass that is on came from a stored true, which
// BootOnly holds every Save to, so the arm has one direction. A section that
// failed to parse carries no value until a Save commits one.
func (l *changeLoop) reconcileRestart(snap settings.Snapshot) {
	var pending health.Facts
	if f := logFormat(snap); f != l.running {
		pending.SetText(status.FactLogFormat, formatNames[f])
	}
	if accounts.BypassEnabled(snap.FileAuth()) && !l.bootBypass {
		pending.SetText(status.FactAuth, status.AuthDisabled)
	}
	l.alerts.Report(status.CodeRestartPending, "", len(pending) > 0, pending)
}
