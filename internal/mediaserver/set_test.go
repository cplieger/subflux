package mediaserver_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestRefreshResolvesTheServerPath(t *testing.T) {
	st := newStore(t)
	f := &fake{}
	s := newSet(t, st, map[string]*fake{"plex": f}, cfg("plex", "http://a"))

	t.Run("derived", func(t *testing.T) {
		if err := s.Refresh(t.Context(), "plex", localMovie); err != nil {
			t.Fatalf("Refresh = %v, want a success", err)
		}
		if got := f.calls(); !slices.Equal(got, []string{serverMovie}) {
			t.Errorf("refreshed %v, want the server path asked once", got)
		}
	})
	t.Run("labels ask the server path", func(t *testing.T) {
		f.byPath = map[string][]mediaserver.Label{serverMovie: {{LanguageTag: "en", Display: "English"}}}
		got, err := s.Labels(t.Context(), localMovie)
		if err != nil || len(got) != 1 || got[0].Err != "" || !slices.Equal(got[0].Labels, f.byPath[serverMovie]) {
			t.Errorf("Labels = %+v %v, want the server path's labels", got, err)
		}
	})
	t.Run("not held sends nothing", func(t *testing.T) {
		before := len(f.calls())
		if err := s.Refresh(t.Context(), "plex", "/elsewhere/Film.mkv"); !errors.Is(err, mediaserver.ErrNotHeld) {
			t.Errorf("Refresh = %v, want ErrNotHeld", err)
		}
		if got := f.calls()[before:]; len(got) != 0 {
			t.Errorf("refreshed %v for a video no folder holds, want nothing", got)
		}
		got, err := s.Labels(t.Context(), "/elsewhere/Film.mkv")
		if err != nil || len(got) != 1 || !got[0].NotHeld || got[0].Err != "" {
			t.Errorf("Labels = %+v %v, want not held", got, err)
		}
	})

	mapped := &fake{}
	m := newSet(t, st, map[string]*fake{"mapped": mapped}, cfg("mapped", "http://a", mediasource.PathMapping{From: "/srv/movies", To: "/local"}))
	t.Run("mapped", func(t *testing.T) {
		if err := m.Refresh(t.Context(), "mapped", "/local/Film/Film.mkv"); err != nil {
			t.Fatalf("Refresh = %v", err)
		}
		if got := mapped.calls(); !slices.Equal(got, []string{serverMovie}) {
			t.Errorf("refreshed %v, want %s", got, serverMovie)
		}
	})
	t.Run("aliased refused", func(t *testing.T) {
		err := m.Refresh(t.Context(), "mapped", serverMovie)
		if se := serverErr(t, err); se.Cause != mediaserver.CauseConfig || httpclient.IsTransient(err) {
			t.Errorf("Refresh = %v, want a permanent refusal", err)
		}
		if !errors.As(err, new(*mediasource.AliasedPathError)) {
			t.Errorf("Refresh = %v, want it to wrap the AliasedPathError", err)
		}
		if text, raised := alert(st, "mapped"); !raised || text != "media server mapped: a refresh failed: subflux refused the request before sending it" {
			t.Errorf("alert %q raised %v, want the refresh failure", text, raised)
		}
	})
	t.Run("success clears the alert", func(t *testing.T) {
		if err := m.Refresh(t.Context(), "mapped", "/local/Film/Film.mkv"); err != nil {
			t.Fatal(err)
		}
		if text, raised := alert(st, "mapped"); raised {
			t.Errorf("alert %q still raised after a success", text)
		}
	})
}

// TestStalledBodyIsTransient: httpclient counts a passed caller deadline as
// final, but the Set's caller passes its per-call bound, so a server that
// sends headers and stalls must be retried. The deadline passes only once
// the real client has the headers and the body read has begun.
func TestStalledBodyIsTransient(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	reading := make(chan struct{})
	f := &fake{refresh: func(ctx context.Context, _ mediaserver.Target) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, http.NoBody)
		if err != nil {
			return err
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			return errors.Join(errBeforeBody, err)
		}
		defer resp.Body.Close()
		close(reading)
		_, err = io.ReadAll(resp.Body)
		return err
	}}
	st := newStore(t)
	s := newSet(t, st, map[string]*fake{"plex": f}, cfg("plex", "http://a"))
	ctx := newStepDeadline(t.Context())
	refreshed := make(chan error, 1)
	go func() { refreshed <- s.Refresh(ctx, "plex", localMovie) }()
	select {
	case <-reading:
	case err := <-refreshed:
		t.Fatalf("Refresh = %v before the body read began", err)
	}
	ctx.pass()
	err := <-refreshed
	if errors.Is(err, errBeforeBody) {
		t.Fatalf("Refresh = %v, the deadline passed before the headers", err)
	}
	if se := serverErr(t, err); se.Cause != mediaserver.CauseDeadline || se.Answered || !httpclient.IsTransient(err) {
		t.Errorf("Refresh = %v (%+v), want the transient deadline, unanswered", err, se)
	}
	if text, raised := alert(st, "plex"); raised {
		t.Errorf("alert %q raised by a transient failure, want none", text)
	}
}

var errBeforeBody = errors.New("the request failed before its body was read")

// stepDeadline is a context whose deadline passes when the test calls pass.
type stepDeadline struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newStepDeadline(parent context.Context) *stepDeadline {
	return &stepDeadline{Context: parent, done: make(chan struct{})}
}

func (c *stepDeadline) pass() { c.once.Do(func() { close(c.done) }) }

func (*stepDeadline) Deadline() (time.Time, bool) { return time.Now().Add(time.Hour), true }

func (c *stepDeadline) Done() <-chan struct{} { return c.done }

func (c *stepDeadline) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// TestDeadlineNeedsDeadlineError: a definite answer the adapter returns as
// the call's deadline passes keeps its verdict; only an error carrying the
// deadline is the transient "did not answer in time".
func TestDeadlineNeedsDeadlineError(t *testing.T) {
	answer := mediaserver.Classified(mediaserver.CauseStatus, http.StatusNotFound, true, nil)
	cases := map[string]struct {
		refresh   func(context.Context, mediaserver.Target) error
		cause     mediaserver.Cause
		transient bool
	}{
		"an answer as the deadline passes": {
			refresh: func(context.Context, mediaserver.Target) error { time.Sleep(2 * time.Second); return answer },
			cause:   mediaserver.CauseStatus,
		},
		"a stall past the deadline": {
			refresh:   func(ctx context.Context, _ mediaserver.Target) error { <-ctx.Done(); return ctx.Err() },
			cause:     mediaserver.CauseDeadline,
			transient: true,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSet(t, newStore(t), map[string]*fake{"plex": {refresh: c.refresh}}, cfg("plex", "http://a"))
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				err := s.Refresh(ctx, "plex", localMovie)
				if se := serverErr(t, err); se.Cause != c.cause || httpclient.IsTransient(err) != c.transient {
					t.Errorf("Refresh = %v, want cause %d transient %v", err, c.cause, c.transient)
				}
			})
		})
	}
}

func TestCancelledRefreshRaisesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := &fake{refresh: func(ctx context.Context, _ mediaserver.Target) error {
		cancel()
		return ctx.Err()
	}}
	st := newStore(t)
	s := newSet(t, st, map[string]*fake{"plex": f}, cfg("plex", "http://a"))
	err := s.Refresh(ctx, "plex", localMovie)
	if !errors.Is(err, context.Canceled) || httpclient.IsTransient(err) {
		t.Errorf("Refresh = %v, want the cancellation, not transient", err)
	}
	if _, raised := alert(st, "plex"); raised {
		t.Error("the caller's cancellation raised the server's alert")
	}
}

// TestTransient503Permanent401: an adapter error no adapter classified is
// unreachable when httpclient calls it transient, else other, and the
// library's type stays reachable.
func TestTransient503Permanent401(t *testing.T) {
	for code, want := range map[int]mediaserver.Cause{http.StatusServiceUnavailable: mediaserver.CauseUnreachable, http.StatusUnauthorized: mediaserver.CauseOther} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			f := &fake{refresh: func(context.Context, mediaserver.Target) error { return httpclient.NewStatusError(code, 0) }}
			s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
			err := s.Refresh(t.Context(), "plex", localMovie)
			if se := serverErr(t, err); se.Cause != want || se.Answered || httpclient.IsTransient(err) != (code == http.StatusServiceUnavailable) {
				t.Errorf("Refresh = %v, want cause %d", err, want)
			}
			if _, ok := errors.AsType[*httpclient.StatusError](err); !ok {
				t.Errorf("Refresh = %v, want errors.As to reach the status error", err)
			}
		})
	}
}

func TestFailedConstructorRecovers(t *testing.T) {
	e := newEnv(t)
	good := &fake{}
	s := e.set(t, map[string]*fake{"good": good}, nil, cfg("good", "http://a"), cfg("broken", "bad"))
	if text, raised := alert(e.st, "broken"); raised {
		t.Errorf("alert %q raised before Activate", text)
	}
	s.Activate()
	if text, raised := alert(e.st, "broken"); !raised || text != "media server broken could not be set up: its settings could not be used" {
		t.Errorf("alert %q %v, want media_server:broken raised for its setup", text, raised)
	}
	if got := s.Servers(); !slices.Equal(got, []string{"good"}) {
		t.Errorf("Servers = %v, want only good", got)
	}
	labels, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(labels) != 2 || labels[1].Server != "broken" || labels[1].Err != "media server broken: setup failed: its settings could not be used" {
		t.Errorf("Labels = %+v %v, want broken's entry carrying its setup error", labels, err)
	}
	if err := s.Ping(t.Context(), "broken"); serverErr(t, err).Cause != mediaserver.CauseSetup || !errors.Is(err, errBadURL) {
		t.Errorf("Ping(broken) = %v, want the setup error wrapping New's", err)
	}
	if err := s.Refresh(t.Context(), "good", localMovie); err != nil {
		t.Errorf("Refresh(good) = %v, want a success beside the broken entry", err)
	}

	e.active(t, nil, s, cfg("good", "http://a"), cfg("broken", "http://fixed"))
	if text, raised := alert(e.st, "broken"); raised {
		t.Errorf("alert %q still raised after a rebuild whose New succeeds", text)
	}
}

func TestNewSetProgrammingFaults(t *testing.T) {
	k := []mediaserver.AdapterKind{fakeKind(nil)}
	other := cfg("x", "http://a")
	other.Type = "jellyfin"
	e := newEnv(t)
	for name, cfgs := range map[string][]mediaserver.Config{
		"unknown type": {other},
		"duplicate id": {cfg("a", "http://a"), cfg("a", "http://b")},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := mediaserver.NewSet(k, cfgs, mediasource.Deps{}, e.st, e.roots.read, e.dir, nil); err == nil {
				t.Error("NewSet succeeded")
			}
		})
	}
	t.Run("no store", func(t *testing.T) {
		if _, err := mediaserver.NewSet(k, nil, mediasource.Deps{}, nil, e.roots.read, e.dir, nil); err == nil {
			t.Error("NewSet succeeded without a status store")
		}
	})
	t.Run("no roots", func(t *testing.T) {
		if _, err := mediaserver.NewSet(k, nil, mediasource.Deps{}, e.st, nil, e.dir, nil); err == nil {
			t.Error("NewSet succeeded without a roots reader")
		}
	})
	t.Run("no dir", func(t *testing.T) {
		if _, err := mediaserver.NewSet(k, nil, mediasource.Deps{}, e.st, e.roots.read, nil, nil); err == nil {
			t.Error("NewSet succeeded without a directory reader")
		}
	})
	t.Run("an uncomparable dir", func(t *testing.T) {
		if _, err := mediaserver.NewSet(k, nil, mediasource.Deps{}, e.st, e.roots.read, sliceDir{}, nil); err == nil {
			t.Error("NewSet succeeded over a directory reader that can't key the reads in flight")
		}
		if _, err := mediaserver.PingServer(t.Context(), k, mediasource.Deps{}, cfg("plex", "http://a"), e.roots.read, sliceDir{}); err == nil {
			t.Error("PingServer succeeded over a directory reader that can't key the reads in flight")
		}
	})
}

// sliceDir is a directory reader whose type is not comparable.
type sliceDir []string

func (sliceDir) ReadDir(name string) ([]fs.DirEntry, error) { return mediaserver.OSDir.ReadDir(name) }
func (sliceDir) Stat(name string) (fs.FileInfo, error)      { return mediaserver.OSDir.Stat(name) }

func TestSetPing(t *testing.T) {
	st := newStore(t)
	down := httpclient.MarkTransient(errtext.New("connection refused"))
	f := &fake{}
	s := newSet(t, st, map[string]*fake{"plex": f}, cfg("plex", "http://a"), cfg("broken", "bad"))
	t.Run("live", func(t *testing.T) {
		if err := s.Ping(t.Context(), "plex"); err != nil {
			t.Errorf("Ping = %v", err)
		}
		if n := f.folderReads(); n != 1 {
			t.Errorf("%d folder reads, want Ping's one", n)
		}
		f.folders = func(context.Context) ([]mediaserver.Folder, error) { return nil, down }
		err := s.Ping(t.Context(), "plex")
		if se := serverErr(t, err); se.Cause != mediaserver.CauseUnreachable || se.Op != "folder read" || !errors.Is(err, down) {
			t.Errorf("Ping = %v, want the unreachable folder read wrapping the adapter's error", err)
		}
		if text, raised := alert(st, "plex"); !raised || text != "media server plex can't be reached: the server could not be reached" {
			t.Errorf("alert %q %v, want the failed read", text, raised)
		}
		f.folders = nil
		if err := s.Ping(t.Context(), "plex"); err != nil {
			t.Errorf("Ping = %v", err)
		}
		if text, raised := alert(st, "plex"); raised {
			t.Errorf("alert %q still raised after a passing Ping", text)
		}
	})
	t.Run("no usable folder", func(t *testing.T) {
		f.setLibs(`D:\Media`)
		defer f.setLibs()
		if err := s.Ping(t.Context(), "plex"); serverErr(t, err).Cause != mediaserver.CauseNoFolder {
			t.Errorf("Ping = %v, want no usable folder", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if err := s.Ping(t.Context(), "nope"); err == nil {
			t.Error("Ping of an unknown server succeeded")
		}
	})
	t.Run("failed constructor", func(t *testing.T) {
		if err := s.Ping(t.Context(), "broken"); !errors.Is(err, errBadURL) {
			t.Errorf("Ping = %v, want New's error", err)
		}
	})
}

// TestSetShutdownCancelsCalls: Shutdown cancels a call blocked in the
// adapter, returns only after it returned, and the call answers the
// transient "server set closed"; no adapter call follows.
func TestSetShutdownCancelsCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var order []string
		f := &fake{refresh: func(ctx context.Context, _ mediaserver.Target) error {
			<-ctx.Done()
			time.Sleep(time.Second)
			order = append(order, "refresh returned")
			return ctx.Err()
		}}
		s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
		refreshed := make(chan error, 1)
		go func() { refreshed <- s.Refresh(t.Context(), "plex", localMovie) }()
		synctest.Wait()
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatalf("Shutdown = %v", err)
		}
		order = append(order, "shutdown returned")
		if !slices.Equal(order, []string{"refresh returned", "shutdown returned"}) {
			t.Errorf("order %v, want Shutdown to wait for the call", order)
		}
		err := <-refreshed
		if se := serverErr(t, err); se.Cause != mediaserver.CauseClosed || !httpclient.IsTransient(err) {
			t.Errorf("Refresh during Shutdown = %v, want the transient closed error", err)
		}
		reads := f.folderReads()
		err = s.Refresh(t.Context(), "plex", localMovie)
		if se := serverErr(t, err); se.Cause != mediaserver.CauseClosed || !httpclient.IsTransient(err) {
			t.Errorf("Refresh after Shutdown = %v, want the transient closed error", err)
		}
		if err := s.Ping(t.Context(), "plex"); serverErr(t, err).Cause != mediaserver.CauseClosed {
			t.Errorf("Ping after Shutdown = %v, want closed", err)
		}
		if got := f.folderReads(); got != reads {
			t.Errorf("%d folder reads after Shutdown, want none", got-reads)
		}
	})
}

func TestSetShutdownHonoursContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		f := &fake{refresh: func(context.Context, mediaserver.Target) error { <-release; return nil }}
		s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
		go func() { _ = s.Refresh(t.Context(), "plex", localMovie) }()
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown = %v, want its context's deadline", err)
		}
		close(release)
		if err := s.Shutdown(t.Context()); err != nil {
			t.Errorf("a later Shutdown = %v, want nil once the call returned", err)
		}
	})
}

// TestShutdownKeepsServerAnswer: an answer the adapter got from the server
// is returned as it is, even when Shutdown began before the Set returned.
func TestShutdownKeepsServerAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{refresh: func(ctx context.Context, _ mediaserver.Target) error {
			<-ctx.Done()
			return mediaserver.Classified(mediaserver.CauseStatus, http.StatusNotFound, true, nil)
		}}
		s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
		refreshed := make(chan error, 1)
		go func() { refreshed <- s.Refresh(t.Context(), "plex", localMovie) }()
		synctest.Wait()
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		err := <-refreshed
		if se := serverErr(t, err); se.Cause != mediaserver.CauseStatus || se.Code != http.StatusNotFound || httpclient.IsTransient(err) {
			t.Errorf("Refresh = %v, want the server's permanent 404", err)
		}
	})
}

func TestLabelsFailOnlyOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boom := errtext.New("boom")
		failing := &fake{labels: func(context.Context, mediaserver.Target) ([]mediaserver.Label, error) { return nil, boom }}
		hung := &fake{labels: func(ctx context.Context, _ mediaserver.Target) ([]mediaserver.Label, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		answering := &fake{byPath: map[string][]mediaserver.Label{serverMovie: {
			{LanguageTag: "en", Display: "English", Flags: language.Flags{HI: true}},
			{LanguageTag: "fr", Display: "Français", Flags: language.Flags{Forced: true}},
		}}}
		s := newSet(t, newStore(t), map[string]*fake{"f": failing, "h": hung, "ok": answering},
			cfg("f", "http://a"), cfg("h", "http://b"), cfg("ok", "http://c"))

		start := time.Now()
		got, err := s.Labels(t.Context(), localMovie)
		if err != nil {
			t.Fatalf("Labels = %v, want per-server failures only", err)
		}
		if waited := time.Since(start); waited != 5*time.Second {
			t.Errorf("Labels took %v, want the 5 s per-server bound", waited)
		}
		if len(got) != 3 || got[0].Server != "f" || got[1].Server != "h" || got[2].Server != "ok" {
			t.Fatalf("Labels = %+v, want f, h, ok in entry order", got)
		}
		if got[0].Err != "media server f: labels failed: the request failed" {
			t.Errorf("f's Err %q, want the neutral failure", got[0].Err)
		}
		if got[1].Err != "media server h: labels failed: the server did not answer in time" {
			t.Errorf("h's Err %q, want the deadline", got[1].Err)
		}
		if want := answering.byPath[serverMovie]; got[2].Err != "" || !slices.Equal(got[2].Labels, want) {
			t.Errorf("ok's answer %+v, want %+v", got[2], want)
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if got, err := s.Labels(ctx, localMovie); !errors.Is(err, context.Canceled) || got != nil {
			t.Errorf("Labels on a cancelled context = %+v %v, want the cancellation", got, err)
		}
	})
}

// TestLabelsEveryConfiguredServer: every configured entry gets its line: a
// failed setup its error, an answer with no sidecar an empty one, and a
// video the server holds no item for not held.
func TestLabelsEveryConfiguredServer(t *testing.T) {
	empty := &fake{}
	gone := &fake{labels: func(context.Context, mediaserver.Target) ([]mediaserver.Label, error) {
		return nil, mediaserver.ErrNotHeld
	}}
	s := newSet(t, newStore(t), map[string]*fake{"empty": empty, "gone": gone}, cfg("empty", "http://a"), cfg("broken", "bad"), cfg("gone", "http://c"))
	got, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 3 {
		t.Fatalf("Labels = %+v %v, want three lines", got, err)
	}
	if l := got[0]; l.Server != "empty" || l.Err != "" || l.NotHeld || len(l.Labels) != 0 {
		t.Errorf("empty's line %+v, want an answer with no labels", l)
	}
	if l := got[1]; l.Server != "broken" || l.Err != "media server broken: setup failed: its settings could not be used" {
		t.Errorf("broken's line %+v, want its setup error", l)
	}
	if l := got[2]; l.Server != "gone" || l.Err != "" || !l.NotHeld {
		t.Errorf("gone's line %+v, want not held", l)
	}
}

// dirty holds every rune class a server's text must not carry into a label.
const dirty = "en\nUS\u202eX\xff"

func TestLabelsBoundedStrings(t *testing.T) {
	clean := mediaserver.Label{File: "Film.en.srt", LanguageTag: "en", Display: "English (SDH)"}
	f := &fake{byPath: map[string][]mediaserver.Label{serverMovie: {
		{File: dirty, LanguageTag: dirty, Display: strings.Repeat("é", 1<<19)},
		clean,
	}}}
	s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
	got, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 1 || len(got[0].Labels) != 2 {
		t.Fatalf("Labels = %+v %v", got, err)
	}
	l := got[0].Labels[0]
	for name, v := range map[string]string{"File": l.File, "LanguageTag": l.LanguageTag, "Display": l.Display} {
		assertBounded(t, name, v)
	}
	if !strings.HasSuffix(l.Display, "…") {
		t.Errorf("Display %q, want the cut marked", l.Display[len(l.Display)-8:])
	}
	if got[0].Labels[1] != clean {
		t.Errorf("clean label %+v, want it unchanged", got[0].Labels[1])
	}
}

// TestMappedCallsSkipRoots: a configured mapping's calls never read
// subflux's roots, whose first read can wait on a media source, so a
// stalled source costs them nothing; the connection test still reads the
// roots for its report.
func TestMappedCallsSkipRoots(t *testing.T) {
	var reads atomic.Int32
	stalled := func(ctx context.Context) ([]string, []media.SourceID) {
		reads.Add(1)
		<-ctx.Done()
		return nil, nil
	}
	f := &fake{byPath: map[string][]mediaserver.Label{serverMovie: {{LanguageTag: "en", Display: "English"}}}}
	mapped := cfg("plex", "http://a", mediasource.PathMapping{From: "/srv/movies", To: "/m/movies"})
	kinds := []mediaserver.AdapterKind{fakeKind(map[string]*fake{"plex": f})}
	s, err := mediaserver.NewSet(kinds, []mediaserver.Config{mapped}, mediasource.Deps{}, newStore(t), stalled, mediaserver.OSDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	s.Activate()
	// A roots read would stall each call until this bound, so a regression
	// fails here rather than hanging.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.Refresh(ctx, "plex", localMovie); err != nil {
		t.Errorf("Refresh = %v", err)
	}
	if err := s.Ping(ctx, "plex"); err != nil {
		t.Errorf("Ping = %v", err)
	}
	if got, err := s.Labels(ctx, localMovie); err != nil || len(got) != 1 || got[0].Err != "" || len(got[0].Labels) != 1 {
		t.Errorf("Labels = %+v %v, want the server's label", got, err)
	}
	if n := reads.Load(); n != 0 {
		t.Errorf("%d roots reads by a configured mapping's calls, want none", n)
	}
	e := newEnv(t)
	rep, err := mediaserver.PingServer(t.Context(), kinds, mediasource.Deps{}, mapped, e.roots.read, mediaserver.OSDir)
	if err != nil || !rep.Known {
		t.Errorf("PingServer = %+v %v, want the mapping checked against the roots", rep, err)
	}
}

// blockingDir is a directory reader whose ReadDir hangs, as on a
// hard-mounted share that went away, until release is closed.
type blockingDir struct {
	release chan struct{}
	reads   atomic.Int32
}

func (d *blockingDir) ReadDir(string) ([]fs.DirEntry, error) {
	d.reads.Add(1)
	<-d.release
	return nil, nil
}

func (*blockingDir) Stat(string) (fs.FileInfo, error) { return mediaserver.OSDir.Stat("/") }

// TestBlockedDirReadBounded: a directory read that hangs ends Labels at its
// own bound with the folder subflux can't read; every later call, a
// replacement Set's and a connection test's included, joins the read still
// in flight; and Shutdown returns without waiting for it.
func TestBlockedDirReadBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &blockingDir{release: make(chan struct{})}
		defer close(d.release)
		e := newEnv(t, "/m")
		e.dir = d
		f := &fake{}
		f.setLibs("/srv/Movies")
		adapters := map[string]*fake{"plex": f}
		s := e.active(t, adapters, nil, cfg("plex", "http://a"))
		const video = "/m/Movies/Film/Film.mkv"
		labels := func(s *mediaserver.Set) {
			t.Helper()
			start := time.Now()
			got, err := s.Labels(t.Context(), video)
			if err != nil || len(got) != 1 || got[0].Err != "media server plex: labels failed: subflux can't read its folder /m" {
				t.Errorf("Labels = %+v %v, want the unreadable folder", got, err)
			}
			if took := time.Since(start); took != 5*time.Second {
				t.Errorf("Labels took %v, want its 5 s bound", took)
			}
		}
		labels(s)
		labels(s)
		next := e.active(t, adapters, s, cfg("plex", "http://a"))
		labels(next)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		rep, err := mediaserver.PingServer(ctx, []mediaserver.AdapterKind{fakeKind(adapters)}, mediasource.Deps{}, cfg("plex", "http://a"), e.roots.read, d)
		if err != nil || rep.Unreadable != "/m" {
			t.Errorf("PingServer = %+v %v, want the unreadable folder reported", rep, err)
		}
		if n := d.reads.Load(); n != 1 {
			t.Errorf("%d reads of /m, want the one still in flight joined", n)
		}
		for _, set := range []*mediaserver.Set{s, next} {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			if err := set.Shutdown(ctx); err != nil {
				t.Errorf("Shutdown = %v while a read hangs, want it to return", err)
			}
			cancel()
		}
	})
}

// TestLabelsRedactSecrets: a label echoing an entry's credential, its own
// or another entry's, carries "[redacted]" in its place.
func TestLabelsRedactSecrets(t *testing.T) {
	f := &fake{byPath: map[string][]mediaserver.Label{serverMovie: {
		{File: "Film.own-token.srt", LanguageTag: "en", Display: "English other-token"},
	}}}
	s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfgToken("plex", "http://a", "own-token"), cfgToken("other", "http://b", "other-token"))
	got, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 2 || len(got[0].Labels) != 1 {
		t.Fatalf("Labels = %+v %v", got, err)
	}
	want := mediaserver.Label{File: "Film.[redacted].srt", LanguageTag: "en", Display: "English [redacted]"}
	if l := got[0].Labels[0]; l != want {
		t.Errorf("label %+v, want %+v", l, want)
	}
}

// TestLabelsRedactBeforeCap: a secret in a labels failure's text that
// straddles the line's own cap is redacted whole, and a secret's
// path-escaped spelling is redacted too.
func TestLabelsRedactBeforeCap(t *testing.T) {
	const prefix = "media server plex: labels failed: found no item named "
	name := strings.Repeat("n", 256-len(prefix)-4) + "own-token"
	f := &fake{labels: func(context.Context, mediaserver.Target) ([]mediaserver.Label, error) {
		return nil, &mediaserver.ServerError{Cause: mediaserver.CauseNotFound, Name: name, Answered: true}
	}}
	s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfgToken("plex", "http://a", "own-token"))
	got, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 1 || strings.Contains(got[0].Err, "own-") || !strings.Contains(got[0].Err, "[redacted]") {
		t.Errorf("Labels = %+v %v, want the whole secret redacted", got, err)
	}

	escaped := &fake{byPath: map[string][]mediaserver.Label{serverMovie: {{File: "Film." + url.PathEscape("own/token") + ".srt"}}}}
	s = newSet(t, newStore(t), map[string]*fake{"plex": escaped}, cfgToken("plex", "http://a", "own/token"))
	got, err = s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 1 || len(got[0].Labels) != 1 || got[0].Labels[0].File != "Film.[redacted].srt" {
		t.Errorf("Labels = %+v %v, want the escaped secret redacted", got, err)
	}
}

// TestCancelDuringDirRead: a call its caller cancels while a directory read
// hangs answers the cancellation, and one Shutdown overtakes answers
// "server set closed", never the folder subflux can't read.
func TestCancelDuringDirRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &blockingDir{release: make(chan struct{})}
		defer close(d.release)
		e := newEnv(t, "/m")
		e.dir = d
		f := &fake{}
		f.setLibs("/srv/Movies")
		s := e.active(t, map[string]*fake{"plex": f}, nil, cfg("plex", "http://a"))
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		if err := s.Refresh(ctx, "plex", "/m/Movies/Film/Film.mkv"); !errors.Is(err, context.Canceled) {
			t.Errorf("Refresh = %v after its caller cancelled, want the cancellation", err)
		}
		done := make(chan error)
		go func() { done <- s.Ping(t.Context(), "plex") }()
		synctest.Wait()
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatalf("Shutdown = %v", err)
		}
		if err := <-done; serverErr(t, err).Cause != mediaserver.CauseClosed {
			t.Errorf("Ping = %v, want server set closed", err)
		}
	})
}

// TestLabelsErrorBounded: an adapter error's own text, however long or
// dirty, never reaches the line, which is the neutral one-line failure.
func TestLabelsErrorBounded(t *testing.T) {
	long := strings.Repeat("line one\nline two "+dirty, 8<<10/24)
	f := &fake{labels: func(context.Context, mediaserver.Target) ([]mediaserver.Label, error) { return nil, errors.New(long) }}
	s := newSet(t, newStore(t), map[string]*fake{"plex": f}, cfg("plex", "http://a"))
	got, err := s.Labels(t.Context(), localMovie)
	if err != nil || len(got) != 1 {
		t.Fatalf("Labels = %+v %v", got, err)
	}
	assertBounded(t, "Err", got[0].Err)
	if got[0].Err != "media server plex: labels failed: the request failed" {
		t.Errorf("Err %q, want the neutral failure", got[0].Err)
	}
}

func assertBounded(t *testing.T, name, v string) {
	t.Helper()
	if !utf8.ValidString(v) || strings.ContainsAny(v, "\n\r\u202e") || len(v) > 512 {
		t.Errorf("%s %.60q (%d bytes), want valid one-line UTF-8 of at most 512 bytes", name, v, len(v))
	}
}
