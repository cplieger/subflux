// Package lines breaks the rules of TestLines once in each place it reads, for
// TestLinesChecker; ok lists what it admits.
package lines

import (
	"context"
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
)

const unnamed = "store closed"

func logf(msg string, n int) { slog.Info(msg, "n", n) }

func note(name string) { slog.Info(name, "retry", true) }

func bad(ctx context.Context, log *slog.Logger) []any {
	slog.Info("the scan started")
	log.WarnContext(ctx, "scan.stalled")
	log.LogAttrs(ctx, slog.LevelError, unnamed)
	logf("scan.Pass."+"started", 1)
	slog.Warn("scan.pass." + stage())
	note("rescan")
	return []any{
		errtext.New("statedb: the store is closed"),
		errtext.Errorf("arr: %w", context.Canceled),
		errtext.Say("adminsock: refused"),
	}
}

func stage() string { return "stalled" }

func ok(ctx context.Context, err error) []any {
	slog.Info("scan.pass.started", "error", "statedb: an attribute value")
	slog.ErrorContext(ctx, "scan.pass."+"failed_again")
	slog.Info("auth." + stage())
	logf("media_root.folder.gone", 1)
	note("scan.rescan.failed")
	return []any{
		errtext.New("the account store failed; the store is closed"),
		errtext.Errorf("%s: %w", errtext.Own("id"), err),
	}
}
