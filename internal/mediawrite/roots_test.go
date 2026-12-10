package mediawrite_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

func TestMissingRootDoesNotShiftOthers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, filepath.Join(b, "Show", "S01E01.mkv"), "video in b")
	store := openStore(t)
	inst := seed(t, store, filepath.Join(b, "Show", "S01E01.mkv"))[0]
	alerts := &fakeAlerts{}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a, b), Alerts: alerts}, nil)
	run(t, w)

	f, err := w.OpenVideo(t.Context(), inst)
	if err != nil {
		t.Fatalf("OpenVideo under b: %v", err)
	}
	defer f.Close()
	if got := readAll(t, f); got != "video in b" {
		t.Errorf("OpenVideo read %q, want the video in b", got)
	}
	if text, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(a))); !ok || !strings.Contains(text, mediawrite.RootID(a)) {
		t.Errorf("alert for missing a = %q, %v; want active, naming %s", text, ok, a)
	}
	if _, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(b))); ok {
		t.Error("b, which is mounted, raised an alert")
	}
}

func TestWriteErrnoSchedulesProbe(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	video := filepath.Join(b, "Show", "S01E01.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	inst := seed(t, store, video)[0]
	alerts := &fakeAlerts{}
	var probes atomic.Int32
	var readOnly atomic.Bool
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b), Alerts: alerts}, func(f *mediawrite.Faults) {
		write := f.ProbeWrite
		f.ProbeWrite = func(ctx context.Context, root *os.Root, log *slog.Logger) error {
			probes.Add(1)
			if readOnly.Load() {
				return &fs.PathError{Op: "open", Path: ".probe", Err: syscall.EROFS}
			}
			return write(ctx, root, log)
		}
		f.CreateStage = func(_ *os.Root, name string) (*os.File, error) {
			if readOnly.Load() {
				return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EROFS}
			}
			return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
		}
	})
	run(t, w)
	if got := probes.Load(); got != 1 {
		t.Fatalf("write probes after boot = %d, want 1", got)
	}

	_, err := w.Deliver(t.Context(), delivery(t, inst, "hello"))
	if !errors.Is(err, syscall.EACCES) || errors.Is(err, mediawrite.ErrRootUnavailable) {
		t.Errorf("EACCES under a writable root = %v, want the path error alone", err)
	}
	if got := probes.Load(); got != 2 {
		t.Errorf("write probes after EACCES = %d, want 2", got)
	}
	if n := alerts.activeCount(); n != 0 {
		t.Errorf("%d alerts active after a path error, want none", n)
	}

	readOnly.Store(true)
	if _, err := w.Deliver(t.Context(), delivery(t, inst, "hello")); !errors.Is(err, mediawrite.ErrRootUnavailable) {
		t.Errorf("EROFS with a failing write probe = %v, want ErrRootUnavailable", err)
	}
	if _, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(b))); !ok {
		t.Error("a read-only root raised no alert")
	}
	if _, err := w.OpenVideo(t.Context(), inst); !errors.Is(err, mediawrite.ErrRootUnavailable) {
		t.Errorf("next call on the read-only root = %v, want ErrRootUnavailable", err)
	}
}

func TestPathErrorRaisesNothing(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	badName := filepath.Join(b, "Show", "S01E01.mkv")
	inUnreadable := filepath.Join(b, "Locked", "S01E02.mkv")
	fine := filepath.Join(b, "Show", "S01E03.mkv")
	for _, v := range []string{badName, inUnreadable, fine} {
		writeFile(t, v, "video")
	}
	store := openStore(t)
	insts := seed(t, store, badName, inUnreadable, fine)
	alerts := &fakeAlerts{}
	var probes atomic.Int32
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b), Alerts: alerts}, func(f *mediawrite.Faults) {
		open, openDir, write := f.Open, f.OpenDir, f.ProbeWrite
		f.Open = func(dir *os.Root, name string) (*os.File, error) {
			if name == "S01E01.mkv" {
				return nil, &fs.PathError{Op: "openat", Path: name, Err: syscall.EILSEQ}
			}
			return open(dir, name)
		}
		f.OpenDir = func(parent *os.Root, name string) (*os.Root, error) {
			if name == "Locked" {
				return nil, &fs.PathError{Op: "openat", Path: name, Err: syscall.EACCES}
			}
			return openDir(parent, name)
		}
		f.ProbeWrite = func(ctx context.Context, root *os.Root, log *slog.Logger) error {
			probes.Add(1)
			return write(ctx, root, log)
		}
	})
	run(t, w)

	for _, tc := range []struct {
		want error
		name string
		i    int
	}{
		{name: "a name the filesystem refuses", want: syscall.EILSEQ, i: 0},
		{name: "an unreadable subfolder", want: syscall.EACCES, i: 1},
	} {
		_, err := w.OpenVideo(t.Context(), insts[tc.i])
		if !errors.Is(err, tc.want) || errors.Is(err, mediawrite.ErrRootUnavailable) {
			t.Errorf("%s: OpenVideo = %v, want the path error alone", tc.name, err)
		}
	}
	f, err := w.OpenVideo(t.Context(), insts[2])
	if err != nil {
		t.Fatalf("a sibling video beside the failing ones: %v", err)
	}
	_ = f.Close()
	if n := alerts.activeCount(); n != 0 {
		t.Errorf("%d alerts active after path errors, want none", n)
	}
	if !mediawrite.Available(w, b) {
		t.Error("path errors made the root unavailable")
	}
	if got := probes.Load(); got != 1 {
		t.Errorf("write probes = %d, want only the boot probe", got)
	}
}

// hangingStat blocks every stat of path while hang is set, until release
// closes, counting each call.
type hangingStat struct {
	release chan struct{}
	path    string
	hang    atomic.Bool
	calls   atomic.Int32
}

func (h *hangingStat) inject(f *mediawrite.Faults) {
	stat := f.Stat
	f.Stat = func(p string) (fs.FileInfo, error) {
		if p == h.path {
			h.calls.Add(1)
			if h.hang.Load() {
				<-h.release
			}
		}
		return stat(p)
	}
}

func TestHungProbeOneOutstanding(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		h := &hangingStat{path: a, release: make(chan struct{})}
		h.hang.Store(true)
		alerts := &fakeAlerts{}
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a), Alerts: alerts}, h.inject)
		run(t, w)
		if mediawrite.Available(w, a) {
			t.Fatal("a root whose probe never answered is available")
		}
		if _, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(a))); !ok {
			t.Error("the overdue root raised no alert")
		}
		for range 5 {
			time.Sleep(mediawrite.ProbeInterval)
			synctest.Wait()
		}
		if got := h.calls.Load(); got != 1 {
			t.Errorf("probes outstanding across five intervals = %d, want 1", got)
		}

		h.hang.Store(false)
		close(h.release)
		synctest.Wait()
		time.Sleep(mediawrite.ProbeInterval)
		synctest.Wait()
		if got := h.calls.Load(); got != 2 {
			t.Errorf("probes after the hung one returned = %d, want 2", got)
		}
		if !mediawrite.Available(w, a) {
			t.Error("the root did not return once its probe answered")
		}
		if _, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(a))); ok {
			t.Error("the alert outlived the root's return")
		}
	})
}

// blockedProbe is a running writer over one root whose write probe blocks
// until release closes.
type blockedProbe struct {
	release chan struct{}
	done    chan error // Run's result
	stop    context.CancelFunc
	wrote   atomic.Bool // the probe's write returned
}

// runBlockedProbe starts Run over root in the caller's bubble and returns
// once its boot probe blocks.
func runBlockedProbe(t *testing.T, store *statedb.Store, root string) *blockedProbe {
	t.Helper()
	p := &blockedProbe{release: make(chan struct{}), done: make(chan error, 1)}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root)}, func(f *mediawrite.Faults) {
		write := f.ProbeWrite
		f.ProbeWrite = func(ctx context.Context, r *os.Root, log *slog.Logger) error {
			<-p.release
			defer p.wrote.Store(true)
			return write(ctx, r, log)
		}
	})
	ctx, stop := context.WithCancel(context.Background())
	p.stop = stop
	go func() { p.done <- w.Run(ctx) }()
	synctest.Wait()
	return p
}

func TestRunWaitsForItsWriteProbe(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		p := runBlockedProbe(t, store, a)
		p.stop()
		time.Sleep(mediawrite.RootProbeTimeout)
		synctest.Wait()
		if len(p.done) != 0 {
			t.Error("Run returned while its write probe was still writing, past its overdue deadline")
		}
		close(p.release)
		if err := <-p.done; err != nil {
			t.Errorf("Run: %v", err)
		}
		if !p.wrote.Load() {
			t.Error("Run returned before its write probe's write did")
		}
	})
}

func TestPeriodicProbeWritesNothing(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "keep"), "x")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		var writes atomic.Int32
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a)}, func(f *mediawrite.Faults) {
			write := f.ProbeWrite
			f.ProbeWrite = func(ctx context.Context, root *os.Root, log *slog.Logger) error {
				writes.Add(1)
				return write(ctx, root, log)
			}
		})
		run(t, w)
		for range 3 {
			time.Sleep(mediawrite.ProbeInterval)
			synctest.Wait()
		}
		if got := writes.Load(); got != 1 {
			t.Errorf("write probes = %d, want the boot probe alone", got)
		}
		entries, err := os.ReadDir(a)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "keep" {
			t.Errorf("root holds %v after the probes, want only keep", entries)
		}
	})
}

func TestHandleSwapUnderBorrow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b := filepath.Join(dir, "b")
	writeFile(t, filepath.Join(b, "old"), "x")
	w := newWriter(t, mediawrite.Deps{Store: openStore(t), Roots: rootsOf(b)}, nil)
	run(t, w)

	held, release, err := mediawrite.Borrow(t.Context(), w, filepath.Join(b, "x.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(b, filepath.Join(dir, "b.unmounted")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(b, "new"), "x")
	if !mediawrite.ProbeNow(t.Context(), w, b) {
		t.Fatal("the remounted root probed unavailable")
	}
	fresh, releaseFresh, err := mediawrite.Borrow(t.Context(), w, filepath.Join(b, "x.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFresh()
	if _, err := fresh.Stat("new"); err != nil {
		t.Errorf("the new handle does not see the remounted root: %v", err)
	}
	if _, err := held.Stat("old"); err != nil {
		t.Errorf("the borrowed handle closed under its borrow: %v", err)
	}
	release()
	if _, err := held.Stat("old"); err == nil {
		t.Error("the replaced handle stayed open after its last borrow returned")
	}
}

func TestLateProbeAcrossRemoveReAdd(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "keep"), "x")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		h := &hangingStat{path: a, release: make(chan struct{})}
		h.hang.Store(true)
		var mu sync.Mutex
		var opened []*os.Root
		roots := rootsOf(a)
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: roots}, func(f *mediawrite.Faults) {
			h.inject(f)
			openRoot := f.OpenRoot
			f.OpenRoot = func(p string) (*os.Root, error) {
				r, err := openRoot(p)
				if err == nil {
					mu.Lock()
					opened = append(opened, r)
					mu.Unlock()
				}
				return r, err
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()
		synctest.Wait()

		time.Sleep(mediawrite.RootProbeTimeout)
		synctest.Wait()
		roots.set()
		w.RootsChanged()
		synctest.Wait()
		h.hang.Store(false)
		roots.set(a)
		w.RootsChanged()
		synctest.Wait()
		current, release, err := mediawrite.Borrow(t.Context(), w, filepath.Join(a, "x.mkv"))
		if err != nil {
			t.Fatalf("the re-added root: %v", err)
		}
		release()

		close(h.release)
		synctest.Wait()
		again, release, err := mediawrite.Borrow(t.Context(), w, filepath.Join(a, "x.mkv"))
		if err != nil {
			t.Fatalf("after the late probe: %v", err)
		}
		release()
		if again != current {
			t.Error("the late probe installed its handle over the re-added root's")
		}
		mu.Lock()
		late := slices.DeleteFunc(slices.Clone(opened), func(r *os.Root) bool { return r == current })
		mu.Unlock()
		if len(late) != 1 {
			t.Fatalf("handles opened besides the current one = %d, want the late probe's", len(late))
		}
		if _, err := late[0].Stat("keep"); err == nil {
			t.Error("the late probe's handle was left open")
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
}

func TestLongRootPathsDistinctAlerts(t *testing.T) {
	t.Parallel()
	prefix := t.TempDir()
	for len(prefix) < 600 {
		prefix = filepath.Join(prefix, strings.Repeat("p", 100))
	}
	a, b := filepath.Join(prefix, "a"), filepath.Join(prefix, "b")
	alerts := &fakeAlerts{}
	w := newWriter(t, mediawrite.Deps{Store: openStore(t), Roots: rootsOf(a, b), Alerts: alerts}, nil)
	run(t, w)
	srcA, srcB := status.MediaRootAlert(mediawrite.RootID(a)), status.MediaRootAlert(mediawrite.RootID(b))
	if srcA == srcB {
		t.Fatal("the two roots share an alert source")
	}
	for _, tc := range []struct {
		src status.AlertSource
		id  string
	}{{srcA, mediawrite.RootID(a)}, {srcB, mediawrite.RootID(b)}} {
		if text, ok := alerts.text(tc.src); !ok || !strings.Contains(text, tc.id) {
			t.Errorf("alert %s = %q, %v; want active, naming its id", tc.src, text, ok)
		}
	}
	if n := alerts.activeCount(); n != 2 {
		t.Errorf("%d alerts active, want 2", n)
	}
}

func TestCallBeforeRunWaits(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	video := filepath.Join(b, "S01E01.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	inst := seed(t, store, video)[0]
	synctest.Test(t, func(t *testing.T) {
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
		got := make(chan error, 1)
		go func() {
			f, err := w.OpenVideo(t.Context(), inst)
			if err == nil {
				_ = f.Close()
			}
			got <- err
		}()
		synctest.Wait()
		select {
		case err := <-got:
			t.Fatalf("OpenVideo answered %v before Run probed", err)
		default:
		}
		run(t, w)
		if err := <-got; err != nil {
			t.Errorf("OpenVideo after the first probe: %v", err)
		}
	})
}

func TestRunJoinsHungProbe(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		h := &hangingStat{path: a, release: make(chan struct{})}
		h.hang.Store(true)
		var probeReturned atomic.Bool
		log, rec := capture.New()
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a), Logger: log}, func(f *mediawrite.Faults) {
			h.inject(f)
			hung := f.Stat
			f.Stat = func(p string) (fs.FileInfo, error) {
				if p == a {
					defer probeReturned.Store(true)
				}
				return hung(p)
			}
		})
		stop, returned := startRun(t, w)
		stop()
		synctest.Wait()
		if returnedYet(t, returned) {
			t.Fatal("Run returned while its probe was still in its syscall")
		}
		if got := w.Outstanding(); !slices.Equal(got, []string{a}) {
			t.Errorf("Outstanding = %q while Run waits on the hung probe, want [%s]", got, a)
		}
		h.hang.Store(false)
		close(h.release)
		synctest.Wait()
		if !returnedYet(t, returned) {
			t.Fatal("Run did not return once its probe did")
		}
		if got := w.Outstanding(); len(got) != 0 {
			t.Errorf("Outstanding = %q after Run returned, want none", got)
		}
		if !probeReturned.Load() {
			t.Error("Run returned before its probe")
		}
		if n := rec.Count("pending writes"); n != 0 {
			t.Errorf("logged %q, want no WARN for the recovery Run's end cut", rec.Messages())
		}
		if !mediawrite.ProbeNow(t.Context(), w, a) {
			t.Error("a probe asked for after Run answered unavailable, want nothing learnt")
		}
		synctest.Wait()
		if got := h.calls.Load(); got != 1 {
			t.Errorf("stats of the root = %d, want only the boot probe's: a probe started after Run", got)
		}
	})
}

func TestRunEndLetsProbeFinishItsWrite(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var cut atomic.Value
		var deadline time.Time
		var bounded bool
		alerts := &fakeAlerts{}
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a), Alerts: alerts}, func(f *mediawrite.Faults) {
			write := f.ProbeWrite
			f.ProbeWrite = func(ctx context.Context, root *os.Root, log *slog.Logger) error {
				deadline, bounded = ctx.Deadline()
				close(entered)
				<-release
				cut.Store(ctx.Err() != nil)
				return write(ctx, root, log)
			}
		})
		start := time.Now()
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan error, 1)
		go func() { returned <- w.Run(ctx) }()
		<-entered
		if want := start.Add(mediawrite.RootProbeTimeout); !bounded || !deadline.Equal(want) {
			t.Errorf("the probe's write has deadline %v (set %v), want %v: its own timeout", deadline, bounded, want)
		}
		cancel()
		synctest.Wait()
		if returnedYet(t, returned) {
			t.Fatal("Run returned while its boot probe was still writing")
		}
		close(release)
		synctest.Wait()
		if !returnedYet(t, returned) {
			t.Fatal("Run did not return once its probe's write did")
		}
		if c, _ := cut.Load().(bool); c {
			t.Error("Run's end cancelled the context of a write the probe had begun")
		}
		if got, ok := alerts.text(status.MediaRootAlert(mediawrite.RootID(a))); ok {
			t.Errorf("alert %q after Run's end, want the root available: the end cut the write", got)
		}
	})
}

// A probe whose answer comes after its deadline fired leaves Run waiting for
// the deadline's callback too.
func TestRunJoinsOverdueCallback(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		h := &hangingStat{path: a, release: make(chan struct{})}
		h.hang.Store(true)
		fired, unpause := make(chan struct{}), make(chan struct{})
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(a)}, func(f *mediawrite.Faults) {
			h.inject(f)
			f.Pause = func(point string) {
				if point == "overdue" {
					close(fired)
					<-unpause
				}
			}
		})
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan error, 1)
		go func() { returned <- w.Run(ctx) }()
		<-fired
		h.hang.Store(false)
		close(h.release)
		cancel()
		synctest.Wait()
		if returnedYet(t, returned) {
			t.Fatal("Run returned while its probe's deadline callback was still running")
		}
		close(unpause)
		synctest.Wait()
		if !returnedYet(t, returned) {
			t.Fatal("Run did not return once the callback did")
		}
	})
}

// stoppingRoots learns its one root only once the pass reading it has
// ended.
type stoppingRoots struct{ path string }

func (r stoppingRoots) MediaRoots(ctx context.Context) ([]string, bool) {
	<-ctx.Done()
	return []string{r.path}, true
}

func (stoppingRoots) RootOrigins(string) []string { return nil }

// A pass the stop overtook while it read the roots starts no probe of what
// it read.
func TestStoppedPassStartsNoProbe(t *testing.T) {
	t.Parallel()
	a := filepath.Join(t.TempDir(), "a")
	writeFile(t, filepath.Join(a, "Show", "S01E01.mkv"), "video")
	store := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		h := &hangingStat{path: a}
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: stoppingRoots{a}}, h.inject)
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan error, 1)
		go func() { returned <- w.Run(ctx) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !returnedYet(t, returned) {
			t.Fatal("Run did not return at its end")
		}
		if n := h.calls.Load(); n != 0 {
			t.Errorf("%d probes of a root the stopped pass read, want none", n)
		}
	})
}

// TestWriteProbeLogsNameTheRoot pins that the write probe logs through a
// logger naming its root by RootID and origin, never by path.
func TestWriteProbeLogsNameTheRoot(t *testing.T) {
	b := filepath.Join(t.TempDir(), "MARKER")
	writeFile(t, filepath.Join(b, "Show", "S01E01.mkv"), "video")
	log, rec := capture.New()
	roots := rootsOf(b)
	roots.setOrigins(b, "sonarr path mapping 1")
	w := newWriter(t, mediawrite.Deps{Store: openStore(t), Roots: roots, Logger: log}, func(f *mediawrite.Faults) {
		write := f.ProbeWrite
		f.ProbeWrite = func(ctx context.Context, root *os.Root, log *slog.Logger) error {
			log.Warn("probe ran")
			return write(ctx, root, log)
		}
	})
	run(t, w)
	if !rec.HasAttr("probe ran", "root", mediawrite.RootID(b)) {
		t.Errorf("logs %q, want the probe's lines naming root %s", logText(rec), mediawrite.RootID(b))
	}
	if !rec.HasAttr("probe ran", "origin", "sonarr path mapping 1") {
		t.Errorf("logs %q, want the probe's lines naming the root's origin", logText(rec))
	}
	if strings.Contains(logText(rec), "MARKER") {
		t.Errorf("logs %q hold the root's path", logText(rec))
	}
}
