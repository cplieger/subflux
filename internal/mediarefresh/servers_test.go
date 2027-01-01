package mediarefresh_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/servertest"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// library is a media server a test scripts: refresh answers each call to look at a
// video, given that video's call count from 1, and down fails every request. It
// records each video it was asked for.
type library struct {
	refresh func(path string, n int) error
	folders error // what it answers for its folders
	unknown bool  // it has a folder subflux does not know, too
	asked   []string
	down    bool
	mu      sync.Mutex
}

func (l *library) Folders(context.Context) ([]mediaserver.Folder, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.down {
		return nil, errGone
	}
	if l.folders != nil {
		return nil, l.folders
	}
	out := []mediaserver.Folder{{Path: "/tv", Library: "1"}}
	if l.unknown {
		out = append(out, mediaserver.Folder{Path: "/home videos", Library: "2"})
	}
	return out, nil
}

func (l *library) Refresh(_ context.Context, t mediaserver.Target) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.down {
		return errGone
	}
	path := t.Path.Unredacted()
	l.asked = append(l.asked, path)
	if l.refresh == nil {
		return nil
	}
	n := 0
	for _, p := range l.asked {
		if p == path {
			n++
		}
	}
	return l.refresh(path, n)
}

func (*library) Labels(context.Context, mediaserver.Target) ([]mediaserver.Label, error) {
	return nil, nil
}

func (l *library) set(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = down
}

func (l *library) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.asked)
}

// warnsOf counts the WARN lines about id.
func (s *servers) warnsOf(id string) (n int) {
	for _, line := range s.logs.warns() {
		if strings.Contains(line, "media_server="+id+" ") {
			n++
		}
	}
	return n
}

const (
	firstVideo  = "/tv/sonarr-a/100/E01.mkv"
	secondVideo = "/tv/sonarr-a/100/E02.mkv"
)

var (
	errGone = mediaserver.Classified(mediaserver.CauseDeadline, 0, false, nil)
	errBusy = mediaserver.Classified(mediaserver.CauseStatus, 503, true, nil)
	errNo   = mediaserver.Classified(mediaserver.CauseStatus, 401, true, nil)
)

// servers runs Servers over r's store. put puts the Set of libs in force.
type servers struct {
	*rig
	now    atomic.Pointer[mediaserver.Set]
	alerts *status.Store
	told   *mediarefresh.Servers
	halt   func() // ends what is running, as a stop of subflux does
}

func newServers(t *testing.T, libs map[string]*library) *servers {
	t.Helper()
	alerts, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	s := &servers{rig: newRig(t, srcA), alerts: alerts}
	s.list(srcA, show{native: "73", tvdb: 100, episodes: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}})
	s.put(libs)
	s.start()
	t.Cleanup(func() { s.halt() })
	return s
}

func (s *servers) start() {
	s.told = mediarefresh.NewServers(s.db, slog.New(slog.NewTextHandler(s.logs, nil)), func() mediarefresh.MediaServers {
		if set := s.now.Load(); set != nil {
			return set
		}
		return nil
	})
	ctx, cancel := context.WithCancel(s.t.Context())
	done := make(chan error, 1)
	go func() { done <- s.told.Run(ctx) }()
	s.told.Look()
	s.halt = func() {
		cancel()
		if err := <-done; err != nil {
			s.t.Errorf("Run = %v, want nil", err)
		}
	}
	synctest.Wait()
}

// put has libs in force and in the store, in the place of those before.
func (s *servers) put(libs map[string]*library) {
	s.t.Helper()
	before, err := s.db.MediaServers(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	err = s.db.Change(s.t.Context(), "change the media servers", func(ctx context.Context, tx *sqlitestore.Tx) error {
		for i := range before {
			if libs[before[i].ID] == nil {
				if err := s.db.DeleteMediaServer(ctx, tx, before[i].ID, statedb.Seen{Tag: before[i].Tag}); err != nil {
					return err
				}
			}
		}
		for id := range libs {
			if slices.ContainsFunc(before, func(r statedb.ServerRow) bool { return r.ID == id }) {
				continue
			}
			if _, err := s.db.AddMediaServer(ctx, tx, &mediaserver.Config{ID: id, Type: "fake", URL: "http://media.example", APIKey: masked.NewSecret("test-key"), Enabled: true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.apply(libs)
}

// apply has libs in force, whatever the store knows.
func (s *servers) apply(libs map[string]*library) {
	s.t.Helper()
	kind := mediaserver.AdapterKind{Type: "fake", New: func(c mediaserver.Config, _ mediasource.Deps) (mediaserver.Adapter, error) { return libs[c.ID], nil }}
	var cfgs []mediaserver.Config
	for id := range libs {
		cfgs = append(cfgs, mediaserver.Config{ID: id, Type: "fake", URL: "http://media.example", APIKey: masked.NewSecret("test-key")})
	}
	roots := func(context.Context) ([]string, []media.SourceID) { return []string{"/tv"}, nil }
	prev := s.now.Load()
	set, err := mediaserver.NewSet([]mediaserver.AdapterKind{kind}, cfgs, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, s.alerts, roots, servertest.Tree("/tv/sonarr-a"), prev)
	if err != nil {
		s.t.Fatal(err)
	}
	set.Activate()
	s.now.Store(set)
	if s.told != nil {
		s.told.Look()
	}
	if prev != nil {
		if err := prev.Shutdown(s.t.Context()); err != nil {
			s.t.Fatal(err)
		}
	}
	s.t.Cleanup(func() { _ = set.Shutdown(context.Background()) })
}

// wrong is the state of id's condition, "" when it has none.
func (s *servers) wrong(id string) string {
	s.t.Helper()
	snap, _ := s.alerts.Snapshot()
	for _, c := range snap.Conditions {
		if c.Code == string(status.CodeMediaServer) && c.ID == id {
			text, _ := c.Facts.Text(status.FactState)
			return text
		}
	}
	return ""
}

// TestServersHearOfEachVideo: every server is asked for the one video whose subtitle
// was saved, retimed or deleted, once for what comes together.
func TestServersHearOfEachVideo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := func(string, int) error { time.Sleep(3 * time.Second); return nil }
		plex, jellyfin := &library{refresh: slow}, &library{refresh: slow}
		s := newServers(t, map[string]*library{"plex": plex, "jellyfin": jellyfin})
		s.deliver(s.ep(srcA, 100, 2))
		after(debounce)
		rec := s.deliver(s.ep(srcA, 100, 1)) // while the servers are busy with the second
		after(time.Second)
		s.retime(rec)
		after(settle)
		s.remove(rec)
		after(settle)
		for name, l := range map[string]*library{"plex": plex, "jellyfin": jellyfin} {
			if got, want := l.got(), []string{secondVideo, firstVideo, firstVideo}; !slices.Equal(got, want) {
				t.Errorf("%s was asked for %q, want %q: a save, another with its retiming, then the removal", name, got, want)
			}
		}
	})
}

// TestServerDownHoldsUpNobody: while one server is down the other hears at once, and
// the first gets everything when it is back, however long that takes.
func TestServerDownHoldsUpNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex, jellyfin := &library{down: true}, &library{}
		s := newServers(t, map[string]*library{"plex": plex, "jellyfin": jellyfin})
		s.deliver(s.ep(srcA, 100, 1))
		after(settle)
		if got := jellyfin.got(); len(got) != 1 {
			t.Fatalf("jellyfin was asked for %q while plex is down, want its video", got)
		}
		after(24 * time.Hour)
		s.deliver(s.ep(srcA, 100, 2))
		after(time.Hour)
		if got := s.wrong("plex"); got != status.StateUnreachable {
			t.Errorf("plex's condition says %q while it is down, want %q", got, status.StateUnreachable)
		}
		plex.set(false)
		after(time.Hour)
		if got := plex.got(); len(got) != 2 {
			t.Errorf("plex was asked for %q once it was back, want both videos", got)
		}
		if got := s.wrong("plex"); got != "" {
			t.Errorf("plex's condition still says %q", got)
		}
	})
}

// TestServerFailingOneVideo: a server that answers but fails for one video is asked
// for the others in between, gives up on that one and shows it.
func TestServerFailingOneVideo(t *testing.T) {
	t.Run("all its folders known", func(t *testing.T) { failingOneVideo(t, false) })
	t.Run("one of its folders unknown", func(t *testing.T) { failingOneVideo(t, true) })
}

func failingOneVideo(t *testing.T, unknown bool) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{unknown: unknown, refresh: func(path string, _ int) error {
			if path == firstVideo {
				return errBusy
			}
			return nil
		}}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		s.deliver(s.ep(srcA, 100, 2))
		after(24 * time.Hour)
		want := []string{firstVideo, secondVideo, firstVideo, firstVideo, firstVideo, firstVideo, firstVideo}
		if got := plex.got(); !slices.Equal(got, want) {
			t.Errorf("plex was asked for %q, want %q", got, want)
		}
		wrong := status.StateRefreshFailed
		if unknown {
			wrong = status.StateUnusable
		}
		if got := s.wrong("plex"); got != wrong {
			t.Errorf("plex's condition says %q, want %q", got, wrong)
		}
		s.halt()
		s.start()
		after(24 * time.Hour)
		if got := plex.got(); len(got) != len(want) {
			t.Errorf("after the next start plex was asked %d times more for a video that was given up", len(got)-len(want))
		}
	})
}

// TestServerFailingEveryVideo: the condition does not wait the longer, the more videos
// a server fails for.
func TestServerFailingEveryVideo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{refresh: func(string, int) error { return errBusy }}
		s := newServers(t, map[string]*library{"plex": plex})
		for n := range 10 {
			s.deliver(s.ep(srcA, 100, n+1))
		}
		after(20 * time.Minute)
		if got := len(plex.got()); got != 60 {
			t.Errorf("plex was asked %d times within 20 minutes, want 6 times for each of 10 videos", got)
		}
		if got := s.wrong("plex"); got != status.StateRefreshFailed {
			t.Errorf("plex's condition says %q, want %q", got, status.StateRefreshFailed)
		}
	})
}

// TestServerInTroubleLosesNothing: a server that answers with an error for everything
// gives up on no video, however long that lasts.
func TestServerInTroubleLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{folders: errBusy}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		after(24 * time.Hour)
		plex.mu.Lock()
		plex.folders = nil
		plex.mu.Unlock()
		after(time.Hour)
		if got := plex.got(); !slices.Equal(got, []string{firstVideo}) {
			t.Errorf("plex was asked for %q once it was well, want the video that waited", got)
		}
	})
}

// TestNoticesOutliveARestart: a media server that was away when subflux ended hears after
// the next start of each video whose subtitles changed, also when nobody knows the servers
// at first. What it was told it hears once.
func TestNoticesOutliveARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex, jellyfin := &library{down: true}, &library{}
		s := newServers(t, map[string]*library{"plex": plex, "jellyfin": jellyfin})
		s.deliver(s.ep(srcA, 100, 1))
		after(time.Minute)
		s.halt()
		set := s.now.Swap(nil)
		plex.set(false)
		s.start()
		after(time.Minute)
		if got := plex.got(); len(got) != 0 {
			t.Errorf("plex was asked for %q before anybody knew it", got)
		}
		s.now.Store(set)
		s.told.Look()
		after(time.Minute)
		s.halt()
		s.start()
		after(time.Minute)
		for id, l := range map[string]*library{"plex": plex, "jellyfin": jellyfin} {
			if got := l.got(); !slices.Equal(got, []string{firstVideo}) {
				t.Errorf("%s was asked for %q, want the video once", id, got)
			}
		}
	})
}

// TestChangeWhileAServerLooks: a subtitle that changes while the server looks at its video is
// told too, also when subflux ends before it can.
func TestChangeWhileAServerLooks(t *testing.T) {
	t.Run("subflux goes on", func(t *testing.T) { changeWhileAServerLooks(t, false) })
	t.Run("subflux ends", func(t *testing.T) { changeWhileAServerLooks(t, true) })
}

func changeWhileAServerLooks(t *testing.T, ends bool) {
	synctest.Test(t, func(t *testing.T) {
		looking, goOn := make(chan struct{}), make(chan struct{})
		plex := &library{}
		plex.refresh = func(_ string, n int) error {
			if n == 1 {
				close(looking)
				<-goOn
			}
			return nil
		}
		s := newServers(t, map[string]*library{"plex": plex})
		rec := s.deliver(s.ep(srcA, 100, 1))
		<-looking
		s.retime(rec)
		go func() { time.Sleep(time.Millisecond); close(goOn) }()
		if ends {
			s.halt()
			s.start()
		}
		after(settle)
		if got := plex.got(); !slices.Equal(got, []string{firstVideo, firstVideo}) {
			t.Errorf("plex was asked for %q, want the video once more after its retiming", got)
		}
	})
}

// TestServerOffAndOn: what waits for a server that somebody switches off and on again, or
// whose key was missing, is told without a new start.
func TestServerOffAndOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{down: true}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		after(time.Minute)
		s.apply(nil)
		after(time.Hour)
		plex.set(false)
		s.apply(map[string]*library{"plex": plex})
		after(time.Hour)
		if got := plex.got(); !slices.Equal(got, []string{firstVideo}) {
			t.Errorf("plex was asked for %q once it was on again, want the video that waited", got)
		}
	})
}

// TestKeyChangedDuringACall: what an old key was refused is asked again with the new one.
func TestKeyChangedDuringACall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := make(chan struct{})
		plex := &library{refresh: func(string, int) error { <-held; return errNo }}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		after(settle)
		mended := &library{}
		go func() { time.Sleep(time.Second); close(held) }()
		s.put(map[string]*library{"plex": mended})
		after(time.Hour)
		if got := mended.got(); !slices.Equal(got, []string{firstVideo}) {
			t.Errorf("plex was asked for %q with the new key, want the video refused under the old one", got)
		}
	})
}

// TestServerRefusesTheKey: a refusal is not tried again, since only another key helps.
func TestServerRefusesTheKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{refresh: func(string, int) error { return errNo }}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		after(24 * time.Hour)
		if got := plex.got(); len(got) != 1 {
			t.Errorf("plex was asked %d times after it refused the key, want 1", len(got))
		}
	})
}

// TestServerRefusesEverything: what waits for a server that refuses its key is told once
// somebody has put the key right, and the log is not filled meanwhile.
func TestServerRefusesEverything(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{folders: errNo}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		after(24 * time.Hour)
		if n := s.warnsOf("plex"); n != 0 || len(plex.got()) != 0 {
			t.Errorf("%d WARN lines and %q asked, want none", n, plex.got())
		}
		mended := &library{}
		s.put(map[string]*library{"plex": mended})
		after(time.Hour)
		if got := mended.got(); !slices.Equal(got, []string{firstVideo}) {
			t.Errorf("plex was asked for %q with the key put right, want the video that waited", got)
		}
	})
}

// TestServersReplaced: what waits for a server goes on under its new address, and
// what waits for a removed one is dropped.
func TestServersReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newServers(t, map[string]*library{"plex": {down: true}, "jellyfin": {down: true}})
		s.deliver(s.ep(srcA, 100, 1))
		after(settle)
		moved, back := &library{}, &library{}
		before := s.warnsOf("jellyfin")
		s.put(map[string]*library{"plex": moved})
		after(time.Hour)
		if n := s.warnsOf("jellyfin") - before; n != 0 {
			t.Errorf("%d WARN lines about a server that was removed, want none", n)
		}
		if got := moved.got(); len(got) != 1 {
			t.Errorf("plex was asked for %q at its new address, want the video that waited", got)
		}
		s.put(map[string]*library{"plex": moved, "jellyfin": back})
		s.deliver(s.ep(srcA, 100, 2))
		after(settle)
		if got := back.got(); len(got) != 1 {
			t.Errorf("a server added again was asked for %q, want only the video written since", got)
		}
	})
}

// TestServerHasNoneOfTheVideos: one line says so when a server has none of what was
// written, since its mappings are then likely wrong.
func TestServerHasNoneOfTheVideos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plex := &library{refresh: func(string, int) error { return mediaserver.ErrNotHeld }}
		s := newServers(t, map[string]*library{"plex": plex})
		s.deliver(s.ep(srcA, 100, 1))
		s.deliver(s.ep(srcA, 100, 2))
		after(settle)
		s.logs.mu.Lock()
		defer s.logs.mu.Unlock()
		if got := s.logs.buf.String(); strings.Count(got, "refresh.videos.missing") != 1 || !strings.Contains(got, "videos=2") {
			t.Errorf("the log says %s, want one line for both videos", got)
		}
	})
}
