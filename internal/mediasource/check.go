package mediasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
)

// CheckSaved is the sources half of the Save check: it probes each entry of
// next that prev lacks or that CompareEntry finds changed or rekeyed from
// prev's entry with its ID, so the adapter's own schema decides which
// fields change what is read; a display-only edit is not probed. The
// entries are probed in parallel, so a Save waits at most one budget; a
// failed probe is a field error at sources[Index], and a good one that
// cannot serve the entry's settings is one at the setting.
func CheckSaved(ctx context.Context, kinds []AdapterKind, deps Deps, prev, next []Config) []formschema.FieldError {
	var due []Config
	for _, c := range next {
		if changedConnection(kinds, prev, &c) {
			due = append(due, c)
		}
	}
	probes := make([]Probe, len(due))
	errs := make([]error, len(due))
	var wg sync.WaitGroup
	for i, c := range due {
		wg.Go(func() { probes[i], errs[i] = ProbeEntry(ctx, kinds, deps, c) })
	}
	wg.Wait()
	var out []formschema.FieldError
	for i, err := range errs {
		at := fmt.Sprintf("sources[%d]", due[i].Index)
		if err != nil {
			out = append(out, formschema.FieldError{Path: at, Message: pingMessage(err)})
			continue
		}
		out = append(out, formschema.Prefix(at, unservedSettings(kinds, &due[i], &probes[i].Capabilities))...)
	}
	return out
}

// unservedSettings are cfg's settings that caps cannot serve: no mappings
// on a source listing no folders, an explicit exclusion on one listing no
// tags.
func unservedSettings(kinds []AdapterKind, cfg *Config, caps *Capabilities) []formschema.FieldError {
	display := cfg.Type
	if k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type }); k >= 0 && kinds[k].Display != "" {
		display = kinds[k].Display
	}
	var out []formschema.FieldError
	if len(cfg.PathMappings) == 0 && !caps.Folders {
		out = append(out, formschema.FieldError{Path: keyPathMappings, Message: display + " lists no folders: add path mappings"})
	}
	if len(cfg.ExcludeTags) > 0 && !caps.Tags {
		out = append(out, formschema.FieldError{Path: keyExcludeTags, Message: display + " lists no tags, so the excluded tags cannot be applied: clear the list"})
	}
	return out
}

func changedConnection(kinds []AdapterKind, prev []Config, c *Config) bool {
	i := slices.IndexFunc(prev, func(p Config) bool { return p.ID == c.ID })
	if i < 0 {
		return true
	}
	switch CompareEntry(kinds, &prev[i], c) {
	case EntrySame, EntryCosmetic:
		return false
	case EntryRekeyed, EntryChanged:
	}
	return true
}

func pingMessage(err error) string {
	var se *SourceError
	if !errors.As(err, &se) {
		return line("the connection check failed: "+errtext.Line(err), maxTitleBytes)
	}
	msg := "the connection check failed (" + se.Cause.String() + ")"
	if se.Err != nil {
		msg += ": " + errtext.Line(se.Err)
	}
	return line(msg, maxTitleBytes)
}

// ProbeEntry builds cfg's adapter with its kind's New and calls Probe under
// probeBudget, guarded and its answer checked and mapped as a Set's probe
// is; it builds no Set, so the save check needs nothing else a Set holds.
// An unknown type or a failing New is a plain error.
func ProbeEntry(ctx context.Context, kinds []AdapterKind, deps Deps, cfg Config) (Probe, error) { //nolint:gocritic // hugeParam: Config is the section value AdapterKind.New takes
	k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type })
	if k < 0 {
		return Probe{}, errtext.Errorf("mediasource: source %s: its type is not a known source type", errtext.Own(string(cfg.ID)))
	}
	ad, err := kinds[k].New(cfg, deps)
	if err != nil {
		return Probe{}, errtext.Errorf("mediasource: source %s: %w", errtext.Own(string(cfg.ID)), err)
	}
	ctx, cancel := context.WithTimeout(ctx, probeBudget)
	defer cancel()
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	a := &answer{src: &source{id: cfg.ID, schema: kinds[k].Schema, cfg: cfg}, log: log, op: opProbe}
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
