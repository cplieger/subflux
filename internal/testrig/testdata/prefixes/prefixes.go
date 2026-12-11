// Package prefixes opens a line with a package prefix in each place
// TestNoPackagePrefix reads once, for TestPrefixChecker; ok lists what it
// admits.
package prefixes

import (
	"context"
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
)

const prefixed = "store: closed"

func logf(msg string, n int) {}

func note(what string) { slog.Info(what + "; retrying") }

func bad(ctx context.Context, log *slog.Logger) []any {
	slog.Info("scan: started")
	log.WarnContext(ctx, "scan.Run: stalled")
	log.LogAttrs(ctx, slog.LevelError, prefixed)
	logf("wrapper: "+"joined", 1)
	slog.Warn("scan: " + stage())
	note("scan: rescan")
	return []any{
		errtext.New("statedb: the store is closed"),
		errtext.Errorf("arr: %w", context.Canceled),
		errtext.Say("adminsock: refused"),
	}
}

func stage() string { return "stalled" }

func ok(ctx context.Context, err error) []any {
	slog.Info("the scan started", "error", "statedb: an attribute value")
	slog.ErrorContext(ctx, "root r1: a sentence that names an id")
	logf("%s: a format", 1)
	note("the rescan failed")
	return []any{
		errtext.New("the account store failed; the store is closed"),
		errtext.Errorf("%s: %w", errtext.Own("id"), err),
	}
}
