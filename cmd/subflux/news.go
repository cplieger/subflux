package main

import (
	"context"
	"errors"
	"path/filepath"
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
)

// audience is a media server as the settings have it.
type audience struct {
	server mediaserver.Server
	paths  []pathSetting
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

// report tells the media servers what changed, until ctx ends.
func (a *app) report(ctx context.Context) {
	every := time.NewTicker(newsEvery)
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-every.C:
			if err := a.tell(ctx, time.Now()); err != nil && ctx.Err() == nil {
				a.log.Error("who has to be told of new subtitles could not be read", "error", err)
			}
		}
	}
}

// tell tells everybody what is due at now. After a server did not answer it is left
// alone for this time.
func (a *app) tell(ctx context.Context, now time.Time) error {
	list, err := a.store.News(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	servers := a.servers
	a.mu.Unlock()
	silent := map[string]bool{}
	for i := range list {
		n := &list[i]
		if n.Next.After(now) || silent[n.Who] || ctx.Err() != nil {
			continue
		}
		s := servers[n.Who]
		if s == nil { // it is not in the settings any more
			err = errors.Join(err, a.store.Told(ctx, n))
			continue
		}
		one, cancel := context.WithTimeout(ctx, time.Minute)
		told := s.server.Tell(one, s.there(n.Video))
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		err = errors.Join(err, a.heard(ctx, n, told, now))
		silent[n.Who] = a.unheard(n.Who, told)
	}
	return err
}

// heard notes how telling n went: it is done, or tried again later.
func (a *app) heard(ctx context.Context, n *store.News, told error, now time.Time) error {
	const first, most = 15 * time.Second, 6 * time.Hour
	unknown := errors.Is(told, mediaserver.ErrNotYet) || errors.Is(told, mediaserver.ErrFolder)
	if told == nil || unknown && n.Tries+1 >= newsTries {
		return a.store.Told(ctx, n)
	}
	n.Next = now.Add(min(first<<(2*min(n.Tries, 10)), most))
	n.Tries++
	return a.store.SetNews(ctx, n)
}

// unheard says what is wrong with a server, and reports whether it did not answer.
func (a *app) unheard(name string, told error) bool {
	switch {
	case errors.Is(told, mediaserver.ErrFolder):
		a.problems.Clear(serverAway, name)
		a.problems.Set(serverFolder, name, nil)
		return false
	case told == nil, errors.Is(told, mediaserver.ErrNotYet):
		a.problems.Clear(serverAway, name)
		a.problems.Clear(serverFolder, name)
		return false
	}
	a.log.Info("a media server could not be told of a new subtitle", "server", name, "error", told)
	a.problems.Set(serverAway, name, nil)
	return true
}
