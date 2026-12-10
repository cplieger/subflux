package mediawrite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// rootState is one configured root. It is replaced, never reused, when its
// path leaves the configuration and returns, so a probe started before that
// finds its state gone and installs nothing.
type rootState struct {
	cur          *rootHandle   // nil while unavailable
	probe        *probeRun     // the outstanding probe, nil when none
	ready        chan struct{} // closed once the first probe and its recovery settle, or the root leaves
	check        chan struct{} // FolderState's slot: one check outstanding
	path         string
	id           string   // rootID of path
	origins      []string // Roots.RootOrigins of path at the last probe pass naming it
	isReady      bool
	gone         bool // left the configuration
	recovered    bool // the handle in cur has had its recovery; calls wait or fail until then
	wantRecovery bool // a probe settled since the last recovery attempt started
	recovering   bool // a recovery attempt is running
}

// rootHandle is borrowed by every operation for its whole call; a replaced
// or removed handle is retired and closes when its last borrow returns.
type rootHandle struct {
	root    *os.Root
	info    fs.FileInfo // the root directory as opened, for os.SameFile
	borrows int
	retired bool
}

// borrowed is one operation's hold on its video's root: rel is the video's
// path inside it, and video the instance's video path as the store read it,
// which each write names so a video the scan moved since is refused.
type borrowed struct {
	w     *Writer
	state *rootState
	h     *rootHandle
	rel   string
	video string
}

func (b *borrowed) release() {
	b.w.mu.Lock()
	defer b.w.mu.Unlock()
	b.h.releaseLocked()
}

func (h *rootHandle) releaseLocked() {
	h.borrows--
	if h.retired && h.borrows == 0 {
		_ = h.root.Close()
	}
}

func (h *rootHandle) retireLocked() {
	h.retired = true
	if h.borrows == 0 {
		_ = h.root.Close()
	}
}

func (rs *rootState) markReadyLocked() {
	if !rs.isReady {
		rs.isReady = true
		close(rs.ready)
	}
}

// applyRootsLocked replaces the configured set with paths, cleaned and
// deduplicated, records the origins of each path origins holds, and
// retains the media_root alerts of exactly that set.
func (w *Writer) applyRootsLocked(paths []string, origins map[string][]string) {
	want := make(map[string]bool, len(paths))
	for _, p := range paths {
		want[filepath.Clean(p)] = true
	}
	for p, rs := range w.paths {
		if want[p] {
			continue
		}
		rs.gone = true
		w.unwritable.clearRoot(p)
		if rs.cur != nil {
			rs.cur.retireLocked()
			rs.cur = nil
		}
		rs.markReadyLocked()
		delete(w.paths, p)
	}
	live := make([]status.AlertSource, 0, len(want))
	for p := range want {
		if w.paths[p] == nil {
			w.paths[p] = &rootState{path: p, id: rootID(p), ready: make(chan struct{}), check: make(chan struct{}, 1)}
		}
		if o, ok := origins[p]; ok {
			w.paths[p].origins = o
		}
		live = append(live, status.MediaRootAlert(rootID(p)))
	}
	slices.Sort(live)
	w.alerts.RetainAlerts(status.MediaRootAlerts, live)
}

// rootID is path's 4-byte SHA-256 prefix in hex, stable across restarts,
// naming the root where its path is not shown. A guessed path still matches
// its id.
func rootID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:4])
}

// labelLocked names rs to the owner: its id, then its origins in
// parentheses when any are known, "3f2a9c1b (sonarr path mapping 2)".
func (rs *rootState) labelLocked() string {
	if len(rs.origins) == 0 {
		return rs.id
	}
	return rs.id + " (" + strings.Join(rs.origins, ", ") + ")"
}

// logAttrsLocked are a log line's attributes naming rs: root, its id, and
// origin when any is known.
func (rs *rootState) logAttrsLocked() []any {
	if len(rs.origins) == 0 {
		return []any{"root", rs.id}
	}
	return []any{"root", rs.id, "origin", strings.Join(rs.origins, ", ")}
}

// stateOfLocked is the deepest configured root containing path lexically.
func (w *Writer) stateOfLocked(path string) (*rootState, string, bool) {
	var best *rootState
	var bestRel string
	for p, rs := range w.paths {
		if !filepath.IsAbs(p) {
			continue
		}
		rel, err := filepath.Rel(p, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		if best == nil || len(p) > len(best.path) {
			best, bestRel = rs, rel
		}
	}
	return best, bestRel, best != nil
}

// borrow maps in's video to its root and holds that root's handle until
// release. It waits for Run's first reading of the roots and for the root's
// first probe and recovery.
func (w *Writer) borrow(ctx context.Context, in *statedb.Instance) (*borrowed, error) {
	if err := wait(ctx, w.started); err != nil {
		return nil, err
	}
	video := filepath.Clean(in.VideoPath)
	for {
		w.mu.Lock()
		rs, rel, ok := w.stateOfLocked(video)
		w.mu.Unlock()
		if !ok {
			w.log.Warn("mediawrite: video is outside every media root", "instance", in.ID)
			return nil, errtext.Errorf("%w: instance %d", ErrOutsideRoot, in.ID)
		}
		if err := wait(ctx, rs.ready); err != nil {
			return nil, err
		}
		if b, held, err := w.hold(rs, rel); held || err != nil {
			if b != nil {
				b.video = in.VideoPath
			}
			return b, err
		}
	}
}

// hold borrows rs's handle; false when rs left the configuration meanwhile,
// so the caller resolves again.
func (w *Writer) hold(rs *rootState, rel string) (*borrowed, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case rs.gone:
		return nil, false, nil
	case rs.cur == nil:
		return nil, false, ErrRootUnavailable
	case !rs.recovered:
		return nil, false, errtext.Errorf("%w: it is recovering its pending writes", ErrRootUnavailable)
	}
	rs.cur.borrows++
	return &borrowed{w: w, state: rs, h: rs.cur, rel: rel}, true, nil
}

func wait(ctx context.Context, ch <-chan struct{}) error {
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
