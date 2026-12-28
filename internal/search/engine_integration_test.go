package search_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

const siteHost = "api.example.test"

// siteSub is one subtitle the scripted site lists.
type siteSub struct{ ID, Release string }

// site is a provider site the test scripts: /search?episode=S01E01 lists
// that episode's subtitles, /download/<id> serves srt for a listed one and
// anything else is a 404. It records each request's path.
type site struct {
	subs  map[string][]siteSub
	paths []string
	mu    sync.Mutex
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	switch {
	case r.URL.Path == "/search":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.subs[r.URL.Query().Get("episode")])
		return
	case strings.HasPrefix(r.URL.Path, "/download/"):
		id := strings.TrimPrefix(r.URL.Path, "/download/")
		for _, subs := range s.subs {
			if slices.ContainsFunc(subs, func(sub siteSub) bool { return sub.ID == id }) {
				_, _ = w.Write(srtBytes)
				return
			}
		}
	}
	http.NotFound(w, r)
}

func (s *site) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.paths)
}

// siteAdapter reads the scripted site through the Client the engine built.
type siteAdapter struct{ c provider.Client }

func (a siteAdapter) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+siteHost+path, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := a.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return provider.ReadAll(resp, 1<<20)
}

func (a siteAdapter) Search(ctx context.Context, q provider.Query) ([]provider.Candidate, error) {
	b, err := a.get(ctx, fmt.Sprintf("/search?episode=S%02dE%02d", q.Numbering.Season, q.Numbering.Episode))
	if err != nil {
		return nil, err
	}
	var subs []siteSub
	if err := json.Unmarshal(b, &subs); err != nil {
		return nil, provider.Fail(provider.Permanent, errtext.Say("the site's answer is not JSON"))
	}
	var out []provider.Candidate
	for _, sub := range subs {
		for _, tag := range q.Langs {
			out = append(out, provider.Candidate{Ref: provider.NewRef(sub.ID), Lang: tag, Release: sub.Release, MatchedBy: rank.ID, MatchedID: media.TVDB})
		}
	}
	return out, nil
}

func (a siteAdapter) Fetch(ctx context.Context, ref provider.Ref) ([]byte, error) {
	return a.get(ctx, "/download/"+ref.Token())
}

// siteEntry is the scripted site's entry, speaking en.
func siteEntry() provider.Entry {
	return provider.Entry{
		ID: "site", Summary: "A provider site the test scripts.", Hosts: []string{siteHost},
		Languages: language.MustProviderMap(provider.WirePairs("en", "en")),
		New: func(c provider.Client, _ formschema.Values) (provider.Adapter, error) {
			return siteAdapter{c: c}, nil
		},
	}
}

// TestEngineScanDeliversAndBacksOff drives the engine end to end over a
// real store, the real writer and a provider site answering on the wire:
// Scan work for an episode the site lists a subtitle for is delivered, and
// for one it lists none for books a no-result row, so a rescan after a
// restart asks the site nothing for it.
func TestEngineScanDeliversAndBacksOff(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		listed, unlisted := episode(1), episode(2)
		s := &site{subs: map[string][]siteSub{"S01E01": {{ID: "sub-1", Release: listed.ReleaseName}}}}
		ctx := providertest.Serve(t, t.Context(), s, siteHost)
		entry := siteEntry()
		r.entries = append(r.entries, entry)
		r.cfgs = append(r.cfgs, providertest.Config(t, entry, ""))
		ids := r.seed(show, nil, listed, unlisted)
		served, empty := ids[0], ids[1]
		r.script(alignedAs(t, timing.Verified))

		stop := drainUnder(ctx, r.engine())
		time.Sleep(time.Hour)
		r.enqueue(statedb.Scan, served, empty)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if err := stop(); !errors.Is(err, context.Canceled) {
			t.Fatalf("Drain = %v, want context.Canceled", err)
		}

		// Both videos share one folder, so its one subtitle is the listed
		// episode's alone.
		stem := strings.TrimSuffix(filepath.Base(listed.VideoPath), ".mkv")
		if subs := r.subtitles(served); !slices.Equal(subs, []string{stem + ".en.srt"}) {
			t.Fatalf("subtitles %q, want only the unnumbered %s.en.srt", subs, stem)
		}
		rec := r.record(served)
		p := rec.Provenance
		if rec.Ordinal != 0 || rec.Locked || p.Manual {
			t.Errorf("record %+v, want an automatic delivery: no ordinal, unlocked", rec)
		}
		if p.Provider != string(entry.ID) || p.Release != listed.ReleaseName || p.MatchedBy != rank.ID || p.Fit != rank.SameRelease {
			t.Errorf("provenance %+v, want the site's %s matched by id at same_release", p, listed.ReleaseName)
		}
		if p.Facts.Source != rank.Same || p.Facts.Group != rank.Same {
			t.Errorf("facts %+v, want the source and the group the video's", p.Facts)
		}
		if p.Timing.Verdict != timing.Verified {
			t.Errorf("timing %+v, want the aligner's verified outcome", p.Timing)
		}
		if d := rowOf(t, r.history(keyOf(t, show, listed)), string(entry.ID), "sub-1"); !d.Delivered || d.Attempt != 1 {
			t.Errorf("download row %+v, want attempt 1 delivered", d)
		}
		noRows := r.noResults(show, 1)
		if len(noRows) != 1 || noRows[0].Key != keyOf(t, show, unlisted) || noRows[0].Provider != string(entry.ID) || noRows[0].Tag != mustTag("en") || noRows[0].Count != 1 {
			t.Fatalf("no-result rows %+v, want one of the site's for S01E02 in en, count 1", noRows)
		}
		if n := r.queued(); n != 0 {
			t.Errorf("%d work rows left, want both acknowledged", n)
		}

		r.reopen()
		before := len(s.requests())
		stop = drainUnder(ctx, r.engine())
		r.enqueue(statedb.Scan, empty)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if err := stop(); !errors.Is(err, context.Canceled) {
			t.Fatalf("rescan Drain = %v, want context.Canceled", err)
		}
		if asked := s.requests()[before:]; len(asked) != 0 {
			t.Errorf("the rescan sent %q, want nothing while the no-result row holds", asked)
		}
		if n := r.queued(); n != 0 {
			t.Errorf("%d work rows left after the rescan, want it acknowledged", n)
		}
	})
}
