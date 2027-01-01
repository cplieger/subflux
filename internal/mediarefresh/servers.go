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

// notices is the store's part: what the servers were not told yet outlives a restart.
type notices interface {
	OnWritten(do func(roots []media.RootKey, videos []string)) (stop func())
	Untold(ctx context.Context) (videos map[string][]string, err error)
	Told(ctx context.Context, server, path string) error
}

// Servers asks every media server to look again at each video whose subtitles
// changed, which none notices by itself. Each server has a queue of its own: one that
// is down holds up no other, and gets its videos once it answers.
type Servers struct {
	store notices
	log   *slog.Logger
	set   func() MediaServers
	stop  func() // ends the store's calls
	wake  chan struct{}
	// queues are the videos each server still has to look at; a server is in it
	// while it has a worker.
	queues map[string][]video
	left   map[string][]string // what each was not told before this start
	news   []string            // not in the queues yet
	mu     sync.Mutex
}

// video is one a server has to look at, and how often it failed for this one alone.
type video struct {
	path  string
	tries int
}

// NewServers hears of every write from now until Run returns. set answers the
// servers of now, nil while there are none to know. Run it once.
func NewServers(store notices, log *slog.Logger, set func() MediaServers) *Servers {
	s := &Servers{store: store, log: log, set: set, wake: make(chan struct{}, 1), queues: map[string][]video{}}
	s.stop = store.OnWritten(func(_ []media.RootKey, videos []string) {
		s.mu.Lock()
		s.news = append(s.news, videos...)
		s.mu.Unlock()
		signal(s.wake)
	})
	return s
}

// Run asks until ctx ends, and returns nil.
func (s *Servers) Run(ctx context.Context) error {
	defer s.stop()
	left, err := s.store.Untold(ctx)
	if err != nil && ctx.Err() == nil {
		s.log.Warn("refresh.videos.unread", "detail", "could not read at which videos the media servers still have to look; they hear of them after the next start", "error", errtext.Line(err), "", errtext.Detail(err))
	}
	if len(left) > 0 {
		s.left = left // nobody else has s yet
		signal(s.wake)
	}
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
		for _, id := range s.share() {
			wg.Go(func() { s.serve(ctx, id) })
		}
	}
}

// share queues the new videos for every server, and answers the servers that need
// a worker for them. Until somebody knows the servers, it has itself called again.
func (s *Servers) share() (idle []string) {
	set := s.set()
	if set == nil {
		signal(s.wake)
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range set.Servers() {
		q, busy := s.queues[id]
		for _, path := range slices.Concat(s.left[id], s.news) {
			if !queued(q, path) {
				q = append(q, video{path: path})
			}
		}
		delete(s.left, id)
		if len(q) > 0 {
			s.queues[id] = q
		}
		if len(q) > 0 && !busy {
			idle = append(idle, id)
		}
	}
	s.news = nil
	return idle
}

func queued(q []video, path string) bool {
	return slices.ContainsFunc(q, func(v video) bool { return v.path == path })
}

// next takes the next video for the server id, none once it has them all or there
// is no such server any more; its worker then ends.
func (s *Servers) next(id string) (video, bool) {
	set := s.set()
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.queues[id]
	if len(q) == 0 || set == nil || !slices.Contains(set.Servers(), id) {
		delete(s.queues, id)
		return video{}, false
	}
	s.queues[id] = q[1:]
	return q[0], true
}

// again puts v back, behind the others of id, and reports whether the next one has
// failed less often, so that nothing has to be waited for.
func (s *Servers) again(id string, v video) (fresher bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !queued(s.queues[id], v.path) {
		s.queues[id] = append(s.queues[id], v)
	}
	return s.queues[id][0].tries < v.tries
}

// done takes path off the list of the server id, unless it has changed again since.
func (s *Servers) done(ctx context.Context, log *slog.Logger, id, path string) {
	s.mu.Lock()
	again := queued(s.queues[id], path) || slices.Contains(s.news, path)
	s.mu.Unlock()
	if again {
		return
	}
	if err := s.store.Told(ctx, id, path); err != nil && ctx.Err() == nil {
		log.Warn("refresh.video.unnoted", "detail", "could not note that the media server has looked at a video; it is asked again after the next start", "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// serve asks id for each of its videos.
func (s *Servers) serve(ctx context.Context, id string) {
	log, wait := s.log.With("media_server_id", id), backoff{}
	var told, missing int
	for {
		v, more := s.next(id)
		if !more {
			break
		}
		set := s.set()
		err := within(ctx, rescanTimeout, func(c context.Context) error { return set.Refresh(c, id, v.path) })
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && s.set() != set: // the settings changed, and err may be about those before
			s.again(id, v)
			continue
		case err == nil:
			told++
		case errors.Is(err, mediaserver.ErrNotHeld):
			missing++
		case keygate.Waits(err): // the gate has said it in the log
			s.again(id, v)
			if httpclient.SleepCtx(ctx, wait.next()) != nil {
				return
			}
			continue
		case !httpclient.IsTransient(err):
			log.Warn("refresh.video.failed", "error", errtext.Line(err), "", errtext.Detail(err))
		default:
			if !s.retry(ctx, log.With("error", errtext.Line(err), "", errtext.Detail(err)), set, id, v, err, &wait) {
				return
			}
			continue
		}
		s.done(ctx, log, id, v.path)
		wait.reset()
	}
	if told == 0 && missing > 0 {
		log.Info("refresh.videos.missing", "detail", "the media server has none of the videos that got subtitles yet; if it should, test it or set its path mappings", "videos", missing)
	}
}

// retry puts v back after err, which can pass, or gives it up, and waits before the
// next one; false once ctx ends.
func (s *Servers) retry(ctx context.Context, log *slog.Logger, set MediaServers, id string, v video, err error, wait *backoff) bool {
	if works(ctx, set, id, err) {
		v.tries++
	}
	if v.tries == maxAttempts {
		set.Skipped(id, err)
		log.Warn("refresh.video.given_up", "detail", "the media server failed to look at a video again on every attempt; the video is skipped", "attempts", v.tries)
		s.done(ctx, log, id, v.path)
		wait.reset()
		return true
	}
	if s.again(id, v) {
		return true
	}
	d := wait.next()
	log.Warn("refresh.video.failed", "detail", "the media server did not look at a video again; retrying", "retry_in", d)
	return httpclient.SleepCtx(ctx, d) == nil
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
