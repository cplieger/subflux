package timing

import (
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/rank"
)

// Config is what of the timing the settings ask for. Its zero value turns sync
// off.
type Config struct{ Sync, AudioFallback bool }

// Plan decides one subtitle's timing pass from its release facts, the
// variant it serves and cfg, in order: sync off, a validated hash, a forced
// variant and the same release are each Skip; a flagged different cut is
// RigidReference, whatever AudioFallback holds; otherwise ReferenceThenAudio
// with AudioFallback on, else ActionReference.
func Plan(f rank.Facts, v language.Variant, cfg Config) Action {
	switch {
	case !cfg.Sync, f.Hash, v == language.Forced, sameRelease(f):
		return Skip
	case f.Cut == rank.Differs:
		return RigidReference
	case cfg.AudioFallback:
		return ReferenceThenAudio
	}
	return ActionReference
}

// sameRelease is the one skip a release match earns. A different group never
// earns it, and a pick chosen by its episode number alone never does, since
// its release can match the video's while it is another episode.
func sameRelease(f rank.Facts) bool {
	return f.Source == rank.Same && f.Group == rank.Same && f.Service != rank.Differs &&
		f.Rate != rank.Differs && f.Cut != rank.Differs && !f.PreRelease && !f.EpisodeByNumber
}
