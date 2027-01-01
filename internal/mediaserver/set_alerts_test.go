package mediaserver_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// TestAmbiguousLeavesAlert: a video under a unit that matches two folders
// equally fails on its own, on a server that is otherwise certain, and
// neither raises nor clears the server's alert.
func TestAmbiguousLeavesAlert(t *testing.T) {
	e := newEnv(t, "/m/x/Movies", "/m/y/Movies", "/n/Movies")
	f := &fake{}
	f.setLibs("/data/x/Movies", "/data/y/Movies")
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	const ambiguous = "/n/Movies/Film/Film.mkv"

	err := s.Refresh(t.Context(), "plex", ambiguous)
	if se := serverErr(t, err); se.Cause != mediaserver.CauseAmbiguous || !mediaserver.IsAmbiguous(err) || httpclient.IsTransient(err) {
		t.Fatalf("Refresh = %v, want a permanent ambiguity", err)
	}
	if want := "media server plex: refresh failed: two of plex's library folders, numbers 1 and 2 among its video library folders, match subflux's folder /n/Movies; set path_mappings for this server"; err.Error() != want {
		t.Errorf("Refresh = %q, want %q", err, want)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q raised by an ambiguous video", text)
	}
	f.refresh = func(context.Context, mediaserver.Target) error {
		return mediaserver.Classified(mediaserver.CauseStatus, http.StatusBadRequest, true, nil)
	}
	if err := s.Refresh(t.Context(), "plex", "/m/x/Movies/Film/Film.mkv"); err == nil {
		t.Fatal("Refresh of the failing video succeeded")
	}
	if got := f.calls(); !slices.Equal(got, []string{"/data/x/Movies/Film/Film.mkv"}) {
		t.Errorf("refreshed %v, want only the certain video", got)
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Fatal("no alert after a permanent refresh failure")
	}
	f.refresh = nil
	if err := s.Refresh(t.Context(), "plex", ambiguous); !mediaserver.IsAmbiguous(err) {
		t.Fatalf("Refresh = %v, want the ambiguity", err)
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Error("an ambiguous video cleared the refresh failure's alert")
	}
}

// TestUncertainRaisesAlert: a library folder no root pairs makes the whole
// server uncertain, which raises its alert until a certain read or a Save
// of path_mappings clears it. Meanwhile the server is told of the videos in
// the folders that do pair.
func TestUncertainRaisesAlert(t *testing.T) {
	e := newEnv(t)
	f := &fake{}
	adapters := map[string]*fake{"plex": f}
	s := e.active(t, adapters, nil, cfg("plex", "http://a"), cfg("other", "http://a"))
	if err := s.Refresh(t.Context(), "plex", localMovie); err != nil {
		t.Fatalf("Refresh = %v", err)
	}
	f.setLibs("/srv/movies", "/srv/archive")
	if err := s.Refresh(t.Context(), "plex", localMovie); err != nil {
		t.Errorf("Refresh of a video in a known folder = %v", err)
	}
	err := s.Refresh(t.Context(), "plex", "/m/elsewhere/Film/Film.mkv")
	if se := serverErr(t, err); se.Cause != mediaserver.CauseUncertain || !mediaserver.IsAmbiguous(err) || !se.Answered {
		t.Fatalf("Refresh = %v, want the uncertain mapping", err)
	}
	if got := f.calls(); len(got) != 2 {
		t.Errorf("refreshed %v, want no request for a video in no known folder", got)
	}
	if text, raised := alert(e.st, "plex"); !raised || text != status.StateUnusable {
		t.Errorf("alert %q %v, want %q", text, raised, status.StateUnusable)
	}

	s2 := e.active(t, adapters, s, cfg("plex", "http://a"), cfg("other", "http://b"))
	if text, raised := alert(e.st, "plex"); !raised || text != status.StateUnusable {
		t.Errorf("after a reload of another entry, alert %q %v, want it kept", text, raised)
	}
	e.roots.set(nil, "radarr")
	if err := s2.Ping(t.Context(), "plex"); err != nil {
		t.Errorf("Ping with roots unknown = %v, want the read's success", err)
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Error("a Ping with roots unknown cleared the uncertain alert")
	}
	e.roots.set([]string{"/m/movies"})
	f.setLibs("/srv/movies")
	if err := s2.Ping(t.Context(), "plex"); err != nil {
		t.Errorf("Ping = %v", err)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q kept once the server is certain", text)
	}

	f.setLibs("/srv/movies", "/srv/archive")
	if err := s2.Ping(t.Context(), "plex"); !mediaserver.IsAmbiguous(err) {
		t.Fatalf("Ping = %v, want the uncertain mapping", err)
	}
	mapped := cfg("plex", "http://a", mediasource.PathMapping{From: "/srv/movies", To: "/m/movies"})
	s3 := e.active(t, adapters, s2, mapped, cfg("other", "http://b"))
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q kept after a Save of path_mappings", text)
	}
	if err := s3.Refresh(t.Context(), "plex", localMovie); err != nil {
		t.Errorf("Refresh with path_mappings = %v, want a success", err)
	}
	if _, raised := alert(e.st, "plex"); raised {
		t.Error("a configured mapping raised the uncertain alert")
	}
}

// TestReplacementFencesAlerts: a Set reports only once active, and a
// replaced Set reports nothing once its successor is.
func TestReplacementFencesAlerts(t *testing.T) {
	e := newEnv(t)
	f := &fake{}
	old := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	next := e.set(t, map[string]*fake{"plex": f}, old, cfg("plex", "bad"))
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q raised by a Set not yet active", text)
	}
	next.Activate()
	if _, raised := alert(e.st, "plex"); !raised {
		t.Fatal("no alert once the failing Set is active")
	}
	if err := old.Refresh(t.Context(), "plex", localMovie); err != nil {
		t.Fatalf("old Refresh = %v", err)
	}
	if err := old.Ping(t.Context(), "plex"); err != nil {
		t.Fatalf("old Ping = %v", err)
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Error("the replaced Set's success cleared the new Set's alert")
	}
}

// TestRefreshFailureOutlivesPing: a skipped video's failure stays raised
// through pings, not-held answers and reloads of other entries, until a
// refresh succeeds or the entry's Config changes; a failed read stays
// raised through a reload until the next read answers.
func TestRefreshFailureOutlivesPing(t *testing.T) {
	e := newEnv(t)
	f := &fake{refresh: func(context.Context, mediaserver.Target) error {
		return mediaserver.Classified(mediaserver.CauseStatus, http.StatusServiceUnavailable, true, nil)
	}}
	adapters := map[string]*fake{"plex": f}
	s := e.active(t, adapters, nil, cfg("plex", "http://a"), cfg("other", "http://a"))
	err := s.Refresh(t.Context(), "plex", localMovie)
	if !httpclient.IsTransient(err) {
		t.Fatalf("Refresh = %v, want a transient 503", err)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Fatalf("alert %q raised by a transient failure", text)
	}
	s.Skipped("plex", err)
	held := func(when string) {
		t.Helper()
		if text, raised := alert(e.st, "plex"); !raised || text != status.StateRefreshFailed {
			t.Errorf("%s: alert %q %v, want %q", when, text, raised, status.StateRefreshFailed)
		}
	}
	held("after the skip")
	if err := s.Ping(t.Context(), "plex"); err != nil {
		t.Fatal(err)
	}
	held("after a Ping")
	if err := s.Refresh(t.Context(), "plex", "/elsewhere/Film.mkv"); !errors.Is(err, mediaserver.ErrNotHeld) {
		t.Fatalf("Refresh = %v, want ErrNotHeld", err)
	}
	held("after a not-held answer")
	s = e.active(t, adapters, s, cfg("plex", "http://a"), cfg("other", "http://b"))
	held("after a reload of another entry")
	f.refresh = nil
	if err := s.Refresh(t.Context(), "plex", localMovie); err != nil {
		t.Fatal(err)
	}
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q kept after a successful refresh", text)
	}

	s.Skipped("plex", err)
	held("after a second skip")
	s = e.active(t, adapters, s, cfg("plex", "http://changed"), cfg("other", "http://b"))
	if text, raised := alert(e.st, "plex"); raised {
		t.Errorf("alert %q kept after a Save changing the entry", text)
	}

	down := httpclient.MarkTransient(errtext.New("connection refused"))
	f.folders = func(context.Context) ([]mediaserver.Folder, error) { return nil, down }
	if err := s.Ping(t.Context(), "plex"); err == nil {
		t.Fatal("Ping of a down server succeeded")
	}
	reads := f.folderReads()
	e.active(t, adapters, s, cfg("plex", "http://changed"), cfg("other", "http://c"))
	if text, raised := alert(e.st, "plex"); !raised || text != status.StateUnreachable {
		t.Errorf("after a reload, alert %q %v, want %q", text, raised, status.StateUnreachable)
	}
	if got := f.folderReads(); got != reads {
		t.Errorf("the reload sent %d folder reads, want none", got-reads)
	}
}

// TestAlertOrdering: a result older than the one that set the evidence is
// dropped, so a Ping that started first and finished last can't clear a
// newer failed read.
func TestAlertOrdering(t *testing.T) {
	e := newEnv(t)
	entered, release := make(chan struct{}), make(chan struct{})
	first := true
	f := &fake{}
	f.folders = func(context.Context) ([]mediaserver.Folder, error) {
		if first {
			first = false
			close(entered)
			<-release
			return []mediaserver.Folder{{Path: "/srv/movies", Library: "a"}}, nil
		}
		return nil, mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, nil)
	}
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	pinged := make(chan error, 1)
	go func() { pinged <- s.Ping(t.Context(), "plex") }()
	<-entered
	if err := s.Refresh(t.Context(), "plex", localMovie); err == nil {
		t.Fatal("Refresh over a refused read succeeded")
	}
	close(release)
	if err := <-pinged; err != nil {
		t.Fatalf("Ping = %v", err)
	}
	if text, raised := alert(e.st, "plex"); !raised || text != status.StateKeyRefused {
		t.Errorf("alert %q %v, want the newer refused read kept", text, raised)
	}
}

// TestUncertaintyOutlivesOlderFailure: a read that can't check the roots
// keeps a held uncertain mapping and is newer than a slow failed read that
// started before it, so that failure can't replace the uncertainty.
func TestUncertaintyOutlivesOlderFailure(t *testing.T) {
	e := newEnv(t)
	var mode atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	f := &fake{folders: func(context.Context) ([]mediaserver.Folder, error) {
		if mode.CompareAndSwap(1, 2) {
			close(entered)
			<-release
			return nil, mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, nil)
		}
		return []mediaserver.Folder{{Path: "/srv/movies", Library: "a"}, {Path: "/srv/archive", Library: "b"}}, nil
	}}
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	if err := s.Ping(t.Context(), "plex"); !mediaserver.IsAmbiguous(err) {
		t.Fatalf("Ping = %v, want the uncertain mapping", err)
	}
	mode.Store(1)
	slow := make(chan error, 1)
	go func() { slow <- s.Ping(t.Context(), "plex") }()
	<-entered
	e.roots.set([]string{"/m/movies"}, "down")
	if err := s.Ping(t.Context(), "plex"); err != nil {
		t.Fatalf("Ping with roots unknown = %v", err)
	}
	close(release)
	if err := <-slow; err == nil {
		t.Fatal("the slow Ping passed")
	}
	if text, raised := alert(e.st, "plex"); !raised || text != status.StateUnusable {
		t.Errorf("alert %q %v, want the uncertainty kept", text, raised)
	}
}

// TestConcurrentActivate: two callers activating one Set at once both
// return with it published and its predecessor fenced.
func TestConcurrentActivate(t *testing.T) {
	e := newEnv(t)
	f := &fake{}
	old := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	next := e.set(t, map[string]*fake{"plex": f}, old, cfg("plex", "bad"))
	var wg sync.WaitGroup
	wg.Go(next.Activate)
	wg.Go(next.Activate)
	wg.Wait()
	if _, raised := alert(e.st, "plex"); !raised {
		t.Error("no alert once the failing Set is active")
	}
	if err := old.Ping(t.Context(), "plex"); err != nil {
		t.Fatalf("old Ping = %v", err)
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Error("the fenced Set's success cleared the alert")
	}
}

// TestRemovedServerClears: a server the successor Set no longer lists
// keeps no condition once that Set activates.
func TestRemovedServerClears(t *testing.T) {
	e := newEnv(t, "/m/Movies")
	f := &fake{}
	f.setLibs("/data/Movies")
	f.refresh = func(context.Context, mediaserver.Target) error {
		return mediaserver.Classified(mediaserver.CauseStatus, http.StatusBadRequest, true, nil)
	}
	old := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
	if err := old.Refresh(t.Context(), "plex", "/m/Movies/Film/Film.mkv"); err == nil {
		t.Fatal("Refresh of the failing video succeeded")
	}
	if _, raised := alert(e.st, "plex"); !raised {
		t.Fatal("no condition after a permanent refresh failure")
	}
	e.active(t, map[string]*fake{"jelly": {}}, old, cfg("jelly", "http://b"))
	if state, raised := alert(e.st, "plex"); raised {
		t.Errorf("the removed server's condition %q outlived it", state)
	}
}
