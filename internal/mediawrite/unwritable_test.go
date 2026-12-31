package mediawrite_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// folders is what the condition of refusing folders names first.
func folders(a *fakeAlerts) (first string, active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, active := a.active[condKey{status.CodeMediaFolder, ""}]
	_ = json.Unmarshal(f[status.FactFolder], &first)
	return first, active
}

func nextWork(t *testing.T, s *statedb.Store) []statedb.Work {
	t.Helper()
	work, err := s.NextWork(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return work
}

// due are the videos that are searched now, in their order.
func due(t *testing.T, s *statedb.Store) (ids []statedb.InstanceID) {
	t.Helper()
	for _, w := range nextWork(t, s) {
		ids = append(ids, w.Inst)
	}
	slices.Sort(ids)
	return ids
}

func TestUnwritableDirSkipsProviderCalls(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		tmp := t.TempDir()
		root := filepath.Join(tmp, "b")
		show := filepath.Join(root, "Show")
		videos := []string{filepath.Join(show, "S01E01.mkv"), filepath.Join(show, "S01E02.mkv"), filepath.Join(root, "Other", "S01E03.mkv")}
		for _, v := range videos {
			writeFile(t, v, "video")
		}
		store := openStoreAt(t, filepath.Join(tmp, "subflux.bolt"), enOnly)
		ids := seed(t, store, videos...)
		var denyStage, denyProbe, denyRemove, rootDown atomic.Bool
		alerts := &fakeAlerts{}
		var frozen atomic.Pointer[fs.FileInfo]
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root), Alerts: alerts}, func(f *mediawrite.Faults) {
			create, remove, stat, dirStat, probe := f.CreateStage, f.Remove, f.Stat, f.DirStat, f.ProbeWrite
			f.ProbeWrite = func(ctx context.Context, dir *os.Root, log *slog.Logger) error {
				if denyProbe.Load() && filepath.Base(dir.Name()) == "Show" {
					return syscall.EROFS
				}
				return probe(ctx, dir, log)
			}
			f.DirStat = func(dir *os.Root) (fs.FileInfo, error) {
				if info := frozen.Load(); info != nil && filepath.Base(dir.Name()) == "Show" {
					return *info, nil
				}
				return dirStat(dir)
			}
			f.CreateStage = func(dir *os.Root, name string) (*os.File, error) {
				if denyStage.Load() && filepath.Base(dir.Name()) == "Show" {
					return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EACCES}
				}
				return create(dir, name)
			}
			f.Remove = func(dir *os.Root, name string) error {
				if denyRemove.Load() && strings.HasPrefix(name, "S01E01.") {
					return &fs.PathError{Op: "unlinkat", Path: name, Err: syscall.EACCES}
				}
				return remove(dir, name)
			}
			f.Stat = func(p string) (fs.FileInfo, error) {
				if rootDown.Load() && p == root {
					return nil, &fs.PathError{Op: "stat", Path: p, Err: syscall.ENOENT}
				}
				return stat(p)
			}
		})
		run(t, w)
		unwritable := func(inst statedb.InstanceID) bool {
			t.Helper()
			inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			return inv.Unwritable
		}
		refused := func(what string) {
			t.Helper()
			denyStage.Store(true)
			denyProbe.Store(true) // the look that follows each refusal finds the same
			if _, err := w.Deliver(t.Context(), delivery(t, ids[0], what)); !errors.Is(err, syscall.EACCES) {
				t.Fatalf("Deliver into the refusing folder = %v, want its EACCES", err)
			}
			if !unwritable(ids[0]) || !unwritable(ids[1]) {
				t.Fatalf("after %s, the instances in the folder list writable", what)
			}
		}

		if unwritable(ids[0]) {
			t.Fatal("a folder nothing was refused in lists unwritable")
		}
		refused("a refused stage")
		if unwritable(ids[2]) {
			t.Error("an instance in another folder lists unwritable")
		}

		// Another program adds a file, which says nothing of subflux's own rights.
		writeFile(t, filepath.Join(show, "poster.jpg"), "picture")
		if !unwritable(ids[0]) {
			t.Error("a file somebody else added ended the refusal")
		}
		denyProbe.Store(false)
		time.Sleep(5*time.Minute + time.Second)
		if unwritable(ids[0]) || unwritable(ids[1]) {
			t.Error("the folder that takes files lists unwritable after the next look")
		}

		if err := store.AckWork(t.Context(), nextWork(t, store)); err != nil { // that of a new library
			t.Fatal(err)
		}
		refused("a second refusal")
		if facts, active := folders(alerts); !active || facts != show {
			t.Errorf("the condition names %q, %v; want %q", facts, active, show)
		}
		time.Sleep(24 * time.Hour)
		if !unwritable(ids[0]) {
			t.Error("the folder that goes on refusing lists writable after 24 hours")
		}
		if n := len(due(t, store)); n != 0 {
			t.Errorf("%d videos are searched meanwhile, want none", n)
		}
		denyProbe.Store(false)
		time.Sleep(5*time.Minute + time.Second)
		if unwritable(ids[0]) {
			t.Error("the folder that takes files again lists unwritable after 5 minutes")
		}
		if _, active := folders(alerts); active {
			t.Error("the condition stays after the folder takes files again")
		}
		if got := due(t, store); !slices.Equal(got, ids[:2]) {
			t.Errorf("the videos %v are searched then, want both of the folder, %v", got, ids[:2])
		}

		refused("a third refusal")
		rootDown.Store(true)
		if mediawrite.ProbeNow(t.Context(), w, root) {
			t.Fatal("the unmounted root probed available")
		}
		rootDown.Store(false)
		if !mediawrite.ProbeNow(t.Context(), w, root) {
			t.Fatal("the remounted root probed unavailable")
		}
		if unwritable(ids[0]) {
			t.Error("the folder still lists unwritable after its root turned unavailable")
		}

		// From here the folder's fstat holds still, as on a share whose
		// directory ctime does not move when an entry is created, so only
		// the writer's own rules can clear or set the memory.
		info, err := os.Stat(show)
		if err != nil {
			t.Fatal(err)
		}
		frozen.Store(&info)
		refused("a fourth refusal")
		denyStage.Store(false)
		if _, err := w.Deliver(t.Context(), delivery(t, ids[1], "lands")); err != nil {
			t.Fatal(err)
		}
		if unwritable(ids[0]) {
			t.Error("a stage created in the folder left it unwritable")
		}

		first, err := w.Deliver(t.Context(), delivery(t, ids[0], "first"))
		if err != nil {
			t.Fatal(err)
		}
		denyRemove.Store(true)
		d := delivery(t, ids[0], "second")
		d.Numbered = true
		d.Supersedes = []mediawrite.Superseded{{File: mediawrite.RefOf(first), Expect: mediawrite.Expectation{Generation: first.Generation, SHA256: first.Identity.SHA256}}}
		if _, err := w.Deliver(t.Context(), d); !errors.Is(err, syscall.EACCES) {
			t.Fatalf("Deliver whose supersede removal is refused = %v, want its EACCES", err)
		}
		if unwritable(ids[0]) || unwritable(ids[1]) {
			t.Error("a refused supersede removal made the folder unwritable")
		}
	})
}
