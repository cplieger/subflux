package mediasource

import (
	"context"
	"log/slog"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
)

// ProbeEntry builds cfg's adapter with its kind's New and calls Probe under
// probeBudget, guarded and its answer checked and mapped as a Set's probe
// is, for a connection test, which needs nothing else a Set holds. An unknown
// type or a failing New is a plain error.
func ProbeEntry(ctx context.Context, kinds []AdapterKind, deps Deps, cfg Config) (Probe, error) {
	k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type })
	if k < 0 {
		return Probe{}, errtext.Errorf("source %s is of no known source type", errtext.Own(string(cfg.ID)))
	}
	ad, err := kinds[k].New(cfg, deps)
	if err != nil {
		return Probe{}, errtext.Errorf("could not build source %s: %w", errtext.Own(string(cfg.ID)), err)
	}
	ctx, cancel := context.WithTimeout(ctx, probeBudget)
	defer cancel()
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	a := &answer{src: &source{id: cfg.ID, cfg: cfg}, log: log, op: opProbe}
	var p Probe
	err = a.guard(func() (err error) { p, err = ad.Probe(ctx); return err })
	if err != nil {
		return Probe{}, fail(ctx, a, err)
	}
	if se := a.probe(&p); se != nil {
		return Probe{}, se
	}
	return p, nil
}
