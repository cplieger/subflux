package mediarefresh

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/statedb"
)

// MediaServers is mediarefresh's subset of *mediaserver.Set. A failed Refresh is on
// the Set's own account a condition of the server.
type MediaServers interface {
	Servers() []string
	Refresh(ctx context.Context, server, videoPath string) error
	Ping(ctx context.Context, server string) error
	Skipped(server string, err error)
}

var _ MediaServers = (*mediaserver.Set)(nil)

// notices are the store's: the videos at which each server still has to look.
type notices interface {
	OnWritten(do func(roots []media.RootKey, videos []string)) (stop func())
	Untold(ctx context.Context, server string, after int64) (n statedb.Notice, found bool, err error)
	Told(ctx context.Context, id int64) error
}

// Servers asks every media server to look again at each video whose subtitles
// changed, which none notices at once by itself. Each server has a worker of its own: one
// that is down holds up no other, and gets its videos once it answers.
type Servers struct {
	store notices
	log   *slog.Logger
	set   func() MediaServers
	stop  func() // ends the store's calls
	wake  chan struct{}
	// busy are the servers with a worker, true once there may be more than it has seen.
	busy map[string]bool
	mu   sync.Mutex
}

// NewServers hears of every write from now until Run returns. set answers the
// servers of now, nil while there are none to know. Run it once.
func NewServers(store notices, log *slog.Logger, set func() MediaServers) *Servers {
	s := &Servers{store: store, log: log, set: set, wake: make(chan struct{}, 1), busy: map[string]bool{}}
	s.stop = store.OnWritten(func([]media.RootKey, []string) { s.Look() })
	return s
}

// Look has Run see what waits for the servers there are now. Call it once set answers
// others than before.
func (s *Servers) Look() { signal(s.wake) }

// Run asks until ctx ends, and returns nil.
func (s *Servers) Run(ctx context.Context) error {
	defer s.stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		}
		if httpclient.SleepCtx(ctx, debounce) != nil {
			return nil
		}
		for _, id := range s.idle() {
			wg.Go(func() { s.serve(ctx, id) })
		}
	}
}

// idle are the servers that need a worker. The others hear that there is more.
func (s *Servers) idle() (ids []string) {
	set := s.set()
	if set == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range set.Servers() {
		_, works := s.busy[id]
		s.busy[id] = works
		if !works {
			ids = append(ids, id)
		}
	}
	return ids
}

// rests ends the worker of id, which has found nothing more; false when there may be
// more since it looked.
func (s *Servers) rests(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] {
		s.busy[id] = false
		return false
	}
	delete(s.busy, id)
	return true
}

// worker asks one server for its videos, the oldest first. Those it fails for come again
// in the next round.
type worker struct {
	*Servers
	log           *slog.Logger
	tries         map[int64]int // how often it failed for one video alone, by the notice
	failed        error         // the last failure of this round
	id            string
	after         int64 // the notice this round has come to
	told, missing int
	wait          backoff
}

func (s *Servers) serve(ctx context.Context, id string) {
	w := &worker{Servers: s, id: id, log: s.log.With("media_server_id", id), tries: map[int64]int{}}
	for {
		set, n, more := w.next(ctx)
		if !more {
			break
		}
		w.ask(ctx, set, n)
	}
	if w.told == 0 && w.missing > 0 {
		w.log.Info("refresh.videos.missing", "detail", "the media server has none of the videos that got subtitles yet; if it should, test it or set its path mappings", "videos", w.missing)
	}
}

// next is the next video and the servers to ask for it; none once this one has them all
// or is gone, or ctx has ended.
func (w *worker) next(ctx context.Context) (MediaServers, statedb.Notice, bool) {
	for ctx.Err() == nil {
		set := w.set()
		if !slices.Contains(set.Servers(), w.id) {
			if w.rests(w.id) {
				break
			}
			continue
		}
		n, found, err := w.store.Untold(ctx, w.id, w.after)
		switch {
		case err != nil:
			w.pause(ctx, "refresh.videos.unread", "could not read at which videos the media server still has to look; retrying", err)
		case found:
			return set, n, true
		case w.failed != nil:
			w.pause(ctx, "refresh.video.failed", "the media server did not look at a video again; retrying", w.failed)
			w.failed, w.after = nil, 0
		case w.rests(w.id):
			return nil, n, false
		}
	}
	return nil, statedb.Notice{}, false
}

// ask has the server look at n. One that is down or refuses its key is asked for the same
// video again after a pause.
func (w *worker) ask(ctx context.Context, set MediaServers, n statedb.Notice) {
	err := within(ctx, rescanTimeout, func(c context.Context) error { return set.Refresh(c, w.id, n.Path) })
	switch {
	case ctx.Err() != nil, err != nil && w.set() != set: // the settings changed, and err may be about those before
		return
	case err == nil:
		w.told++
	case errors.Is(err, mediaserver.ErrNotHeld):
		w.missing++
	case keygate.Waits(err): // the gate has said it in the log
		_ = httpclient.SleepCtx(ctx, w.wait.next())
		return
	case !httpclient.IsTransient(err):
		w.log.Warn("refresh.video.failed", "error", errtext.Line(err), "", errtext.Detail(err))
	case !works(ctx, set, w.id, err):
		w.pause(ctx, "refresh.video.failed", "the media server did not look at a video again; retrying", err)
		return
	default:
		w.tries[n.ID]++
		if w.tries[n.ID] < maxAttempts {
			w.failed, w.after = err, n.ID
			return
		}
		set.Skipped(w.id, err)
		w.log.Warn("refresh.video.given_up", "detail", "the media server failed to look at a video again on every attempt; the video is skipped",
			"attempts", maxAttempts, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	if terr := w.store.Told(ctx, n.ID); terr != nil && ctx.Err() == nil {
		w.log.Warn("refresh.video.unnoted", "detail", "could not note that the media server has looked at a video; it is asked again later", "error", errtext.Line(terr), "", errtext.Detail(terr))
	}
	w.after = n.ID
	w.wait.reset()
}

// pause logs err and waits before the next try, or until ctx ends.
func (w *worker) pause(ctx context.Context, event, detail string, err error) {
	if ctx.Err() != nil {
		return
	}
	d := w.wait.next()
	w.log.Warn(event, "detail", detail, "retry_in", d, "error", errtext.Line(err), "", errtext.Detail(err))
	_ = httpclient.SleepCtx(ctx, d)
}

// works reports whether id answers for its folders after err, also when one of them is
// unknown, so that err is about the video alone.
func works(ctx context.Context, set MediaServers, id string, err error) bool {
	if e, ok := errors.AsType[*mediaserver.ServerError](err); ok && e.Cause == mediaserver.CauseRootsUnknown {
		return false
	}
	err = within(ctx, rescanTimeout, func(c context.Context) error { return set.Ping(c, id) })
	return err == nil || mediaserver.IsAmbiguous(err)
}
