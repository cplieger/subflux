package mediawrite_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/status"
)

// onDevice is a file's facts as if it lay on another device.
type onDevice struct {
	fs.FileInfo
	device uint64
}

func (d onDevice) Sys() any { return &syscall.Stat_t{Dev: d.device} }

// TestReasonOfARoot: the condition says why a media root cannot be used. A path of a source
// that nobody has mounted is told from one that is missing in a share that is mounted, and a
// new library's empty folder is none.
func TestReasonOfARoot(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		make  func(t *testing.T, root string) // makes the root, if it is there
		share bool                            // the folder above is a mount
		video bool                            // a source lists a video in it
		want  string
	}{
		"not mounted":                   {nil, false, true, status.ReasonNotMounted},
		"missing in a share":            {nil, true, true, status.ReasonMissing},
		"empty, with videos known":      {mkdir, true, true, status.ReasonEmpty},
		"empty, and the library is too": {mkdir, true, false, ""},
		"a folder with a file":          {func(t *testing.T, root string) { t.Helper(); writeFile(t, filepath.Join(root, "x"), "x") }, true, true, ""},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			share := t.TempDir()
			root := filepath.Join(share, "tv")
			if c.make != nil {
				c.make(t, root)
			}
			store := openStore(t)
			if c.video {
				seed(t, store, filepath.Join(root, "Show", "S01E01.mkv"))
			} else {
				seed(t, store, filepath.Join(share, "tv-too", "S01E01.mkv")) // below another folder of that name's beginning
			}
			alerts := &fakeAlerts{}
			w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root), Alerts: alerts}, func(f *mediawrite.Faults) {
				stat := f.Stat
				f.Stat = func(p string) (fs.FileInfo, error) {
					info, err := stat(p)
					if err != nil || strings.HasPrefix(p, root) {
						return info, err
					}
					if c.share && p == share {
						return onDevice{info, 2}, nil
					}
					return onDevice{info, 1}, nil
				}
			})
			run(t, w)
			facts, down := alerts.facts(status.CodeMediaRoot, mediawrite.RootID(root))
			var got string
			_ = json.Unmarshal(facts[status.FactReason], &got)
			if got != c.want || down != (c.want != "") {
				t.Errorf("the condition stands: %v, because of %q; want %q", down, got, c.want)
			}
		})
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestFullDisk: a disk with no room is told of like a folder that refuses files, and its
// videos are not searched meanwhile. What is there can still be read.
func TestFullDisk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "tv")
		video := filepath.Join(root, "Show", "S01E01.mkv")
		writeFile(t, video, "video")
		store := openStoreAt(t, filepath.Join(t.TempDir(), "subflux.bolt"), enOnly)
		ids := seed(t, store, video)
		var full atomic.Bool
		full.Store(true)
		alerts := &fakeAlerts{}
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root), Alerts: alerts}, func(f *mediawrite.Faults) {
			write, probe := f.Write, f.ProbeWrite
			f.Write = func(file *os.File, b []byte) error {
				if full.Load() {
					return &fs.PathError{Op: "write", Path: file.Name(), Err: syscall.ENOSPC}
				}
				return write(file, b)
			}
			f.ProbeWrite = fullProbe(&full, probe)
		})
		full.Store(false) // the first look at the share finds room
		run(t, w)
		full.Store(true)
		if _, err := w.Deliver(t.Context(), delivery(t, ids[0], "one")); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("Deliver = %v, want no room", err)
		}
		if first, active := folders(alerts); !active || first != filepath.Dir(video) {
			t.Errorf("the condition names %q, %v; want the folder", first, active)
		}
		if inv, err := w.List(t.Context(), ids[0], mediawrite.ListOptions{}); err != nil || !inv.Unwritable {
			t.Errorf("List = %+v, %v; want the folder to refuse files and still be read", inv, err)
		}
		if alerts.rootDown(root) {
			t.Error("the whole share counts as away")
		}
		full.Store(false)
		time.Sleep(5*time.Minute + time.Second)
		if _, active := folders(alerts); active {
			t.Error("the condition stays once there is room again")
		}
	})
}

func fullProbe(full *atomic.Bool, probe func(context.Context, *os.Root, *slog.Logger) error) func(context.Context, *os.Root, *slog.Logger) error {
	return func(ctx context.Context, dir *os.Root, log *slog.Logger) error {
		if full.Load() {
			return syscall.ENOSPC
		}
		return probe(ctx, dir, log)
	}
}
