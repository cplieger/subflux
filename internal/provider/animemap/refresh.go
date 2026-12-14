package animemap

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/panicguard"
	"github.com/cplieger/subflux/internal/provider"
)

const (
	// maxAge is how long a good refresh holds before the next search checks
	// the latest tag again.
	maxAge = 6 * time.Hour
	// holdOff is the wait after a refresh that loaded nothing new and did not
	// confirm the held tag.
	holdOff = 30 * time.Minute
	// staleAfter is the age of the last good refresh at which a failed
	// refresh raises the provider_data condition.
	staleAfter = 24 * time.Hour
	// refreshTimeout bounds one refresh, every try of its requests included:
	// the file is about 13 MB, and mapread's waits between its 3 tries of a
	// step add at most 3 seconds.
	refreshTimeout = 2 * time.Minute
	// callerWait keeps 20 of a search's 30 seconds for the search itself.
	callerWait = 10 * time.Second
)

var source = mapread.Source{Repo: "cplieger/animap"}

// build is the Refresher's Build; a test holds or breaks a refresh by
// replacing it.
var build = func(f *mapread.Fetched) (*mapread.Index, error) { return mapread.NewIndex(f.Document), nil }

// causeLine is err in subflux's words: the status a *StatusError holds and
// never its URL, which for a release asset carries a signed query; the
// refusal mapread's sentinel names; else err's errtext line.
func causeLine(err error) string {
	if ve, ok := errors.AsType[*mapread.VersionError](err); ok {
		return "the map is document version " + strconv.Itoa(ve.Found) + ", which this reader does not read"
	}
	status := ""
	if se, ok := errors.AsType[*mapread.StatusError](err); ok {
		status = "HTTP " + strconv.Itoa(se.Code)
		if se.RateLimited() {
			status += ", rate limited"
		}
	}
	switch {
	case errors.Is(err, mapread.ErrProvenance):
		return "the release was not made by animap's publish workflow"
	case errors.Is(err, mapread.ErrRedirect) && status != "":
		return "a redirect was refused (" + status + ")"
	case errors.Is(err, mapread.ErrRedirect):
		return "a redirect was refused"
	case status != "":
		return status
	case errors.Is(err, mapread.ErrChecksum):
		return "the map does not match its checksum"
	case errors.Is(err, mapread.ErrVersion):
		return "the map is a document version this reader does not read"
	case errors.Is(err, mapread.ErrTooLarge):
		return "the map is over a decode limit"
	case errors.Is(err, mapread.ErrNotDocument):
		return "the answer is not an anime map"
	case errors.Is(err, mapread.ErrInvalid):
		return "the map is invalid"
	case errors.Is(err, mapread.ErrRelease):
		return "the release answer is not one subflux reads"
	}
	return errtext.Line(err)
}

// result is one Refresh's answer.
type result struct {
	err   error
	index *mapread.Index
	held  mapread.Held
	out   mapread.Outcome
}

// refresher reads animap's releases over c.
func refresher(c provider.Client) *mapread.Refresher[*mapread.Index] {
	return &mapread.Refresher[*mapread.Index]{Client: c.HTTPClient(), Build: build, Source: source}
}

func (m *Map) refresh(ctx context.Context, c provider.Client) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	m.mu.Lock()
	r := result{held: m.held, out: mapread.Failed}
	m.mu.Unlock()
	rf := refresher(c)
	if err := panicguard.Run(slog.Default(), "the anime map refresh panicked", func() error {
		r.held, r.index, r.out, r.err = rf.Refresh(ctx, r.held)
		return nil
	}); err != nil {
		r.out, r.err = mapread.Failed, err
	}
	cancel()
	m.finish(&r)
}

// finish records a refresh's result, logs it and reports the condition to
// every registered entry; a refresh ending after Close records nothing. It
// is the refresh's last act and closes the flight it clears before unlocking:
// a Close finding no flight returns at once, so it must never see the flight
// cleared while its goroutine still runs.
func (m *Map) finish(r *result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	done := m.flight
	defer close(done)
	m.flight = nil
	m.cancel()
	if m.closed {
		return
	}
	now := time.Now()
	m.held = r.held
	switch r.out {
	case mapread.Loaded:
		m.index = r.index
		slog.Info("the anime map is indexed", "tag", r.held.Tag)
		fallthrough
	case mapread.Unchanged:
		m.good, m.streak = now, false
		m.cond = condition{}
	default:
		m.holdUntil = now.Add(holdOff)
		m.logFailure(r)
		m.cond = condition{since: m.good, active: m.index == nil || now.Sub(m.good) >= staleAfter}
	}
	for _, report := range m.reports {
		report(m.cond.active, m.cond.since)
	}
}

// logFailure logs WARN for each tag refused anew and once per streak of
// other failures, and DEBUG for the rest.
func (m *Map) logFailure(r *result) {
	class := "transient"
	if _, ok := errors.AsType[*mapread.RefusedError](r.err); ok || mapread.Refusal(r.err) != nil {
		class = "permanent"
	}
	attrs := []any{"class", class, "held", r.held.Tag, "err", causeLine(r.err)}
	if re, ok := errors.AsType[*mapread.RefusedError](r.err); ok {
		attrs = append(attrs, "tag", re.Tag)
	} else if r.out == mapread.Rejected {
		attrs = append(attrs, "tag", r.held.Refused.Tag)
	}
	if se, ok := errors.AsType[*mapread.StatusError](r.err); ok {
		attrs = append(attrs, "status", se.Code)
	}
	if ve, ok := errors.AsType[*mapread.VersionError](r.err); ok {
		attrs = append(attrs, "version", ve.Found)
	}
	if r.out == mapread.Rejected || !m.streak {
		slog.Warn("the anime map refresh failed, keeping the held one", attrs...)
	} else {
		slog.Debug("the anime map refresh failed, keeping the held one", attrs...)
	}
	m.streak = true
}
