package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/store"
)

const (
	// newsEvery is how often those who have to be told are looked for.
	newsEvery = 10 * time.Second
	// newsTries is how often a server is told of a video it does not know: it finds
	// the subtitle with the video when it scans.
	newsTries = 6
	// newsPause is between two for the same server.
	newsPause = 200 * time.Millisecond
)

// audience is a media server as the settings have it.
type audience struct {
	server mediaserver.Server // nil when its settings cannot be used
	paths  []pathSetting
	fresh  time.Time // since when these are its settings: what waited is due again
	until  time.Time // it did not answer and is left alone
	lost   string    // a video whose folder no library of it has
	failed int       // how often in a row it did not answer
}

// there is path as the server sees it.
func (a *audience) there(path string) string {
	out, longest := path, -1
	for _, p := range a.paths {
		here := filepath.Clean(p.Here)
		if rel, err := filepath.Rel(here, path); err == nil && filepath.IsLocal(rel) && len(here) > longest {
			out, longest = filepath.Join(p.There, rel), len(here)
		}
	}
	return out
}

// dueAnew reports whether n was tried last with the settings before these.
func (a *audience) dueAnew(n *store.News) bool {
	return n.Tries > 0 && n.Next.Add(-wait(n.Tries-1)).Before(a.fresh)
}

// report tells the media servers what changed, until ctx ends.
func (a *app) report(ctx context.Context) {
	every := time.NewTicker(newsEvery)
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-every.C:
			if err := a.tell(ctx); err != nil && ctx.Err() == nil {
				a.log.Error("who has to be told of new subtitles could not be read", "error", err)
			}
		}
	}
}

// tell tells every server what is due, all of them at the same time: a slow one
// holds up no other.
func (a *app) tell(ctx context.Context) error {
	list, err := a.store.News(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	servers := a.servers
	a.mu.Unlock()
	of := map[string][]store.News{}
	for i := range list {
		of[list[i].Who] = append(of[list[i].Who], list[i])
	}
	var all sync.WaitGroup
	failed := make(chan error, len(of))
	for name, news := range of {
		all.Go(func() {
			s, known := servers[name]
			if !known { // it is not in the settings any more
				failed <- a.forget(ctx, news)
				return
			}
			failed <- a.tellOne(ctx, name, s, news)
		})
	}
	all.Wait()
	close(failed)
	for one := range failed {
		err = errors.Join(err, one)
	}
	return err
}

func (a *app) forget(ctx context.Context, news []store.News) error {
	var err error
	for i := range news {
		err = errors.Join(err, a.store.Told(ctx, &news[i]))
	}
	return err
}

// tellOne tells one server. When it does not answer it is left alone for a while,
// longer each time.
func (a *app) tellOne(ctx context.Context, name string, s *audience, news []store.News) error {
	for i := range news {
		n := &news[i]
		if s.server == nil || time.Now().Before(s.until) {
			return nil
		}
		if n.Next.After(time.Now()) && !s.dueAnew(n) {
			continue
		}
		one, cancel := context.WithTimeout(ctx, time.Minute)
		told := s.server.Tell(one, s.there(n.Video))
		cancel()
		if told != nil && ctx.Err() != nil {
			return nil
		}
		if err := a.heard(context.WithoutCancel(ctx), name, s, n, told); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(newsPause):
		}
	}
	return nil
}

// wait is how long after the nth failure in a row something is tried again.
func wait(n int) time.Duration {
	const first, most = 15 * time.Second, 6 * time.Hour
	return min(first<<(2*min(n, 10)), most)
}

// heard notes how telling n went: it is done, tried again later, or given up.
func (a *app) heard(ctx context.Context, name string, s *audience, n *store.News, told error) error {
	lost, unknown := errors.Is(told, mediaserver.ErrFolder), errors.Is(told, mediaserver.ErrNotYet)
	if told != nil && !lost && !unknown {
		a.log.Info("a media server could not be told of a new subtitle", "server", name, "error", told)
		a.problems.Set(serverAway, name, nil)
		s.until, s.failed = time.Now().Add(wait(s.failed)), s.failed+1
		return nil // the news waits as it is
	}
	s.failed = 0
	a.problems.Clear(serverAway, name)
	switch {
	case lost:
		s.lost = n.Video
		a.problems.Set(serverFolder, name, nil)
	case n.Video == s.lost: // the library is there now
		s.lost = ""
		a.problems.Clear(serverFolder, name)
	}
	if told == nil || n.Tries+1 >= newsTries {
		return a.store.Told(ctx, n)
	}
	n.Next = time.Now().Add(wait(n.Tries))
	n.Tries++
	return a.store.SetNews(ctx, n)
}
