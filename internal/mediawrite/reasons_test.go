package mediawrite_test

import (
	"encoding/json"
	"errors"
	"io/fs"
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
		own   bool                            // and it is subflux's own
		video bool                            // a source lists a video in it
		want  string
	}{
		"not mounted":                           {video: true, want: status.ReasonNotMounted},
		"below the folder of subflux itself":    {share: true, own: true, video: true, want: status.ReasonNotMounted},
		"missing in a share":                    {share: true, video: true, want: status.ReasonMissing},
		"missing, and nobody lists a video":     {share: true},
		"not mounted, and nobody lists a video": {},
		"empty, with videos known":              {make: mkdir, share: true, video: true, want: status.ReasonEmpty},
		"empty, and the library is too":         {make: mkdir, share: true},
		"a folder with a file":                  {make: func(t *testing.T, root string) { t.Helper(); writeFile(t, filepath.Join(root, "x"), "x") }, share: true, video: true},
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
			deps := mediawrite.Deps{Store: store, Roots: rootsOf(root), Alerts: alerts, StateDir: "/data"}
			if c.own {
				deps.StateDir = share
			}
			w := newWriter(t, deps, func(f *mediawrite.Faults) {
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

// TestFullDisk: a disk with no room for a subtitle is told of like a folder that refuses
// files, and its videos are not searched until one of that size fits. What is there can
// still be read.
func TestFullDisk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "tv")
		video := filepath.Join(root, "Show", "S01E01.mkv")
		writeFile(t, video, "video")
		store := openStoreAt(t, filepath.Join(t.TempDir(), "subflux.bolt"), enOnly)
		ids := seed(t, store, video)
		var free atomic.Int64
		free.Store(1 << 20)
		alerts := &fakeAlerts{}
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root), Alerts: alerts}, func(f *mediawrite.Faults) {
			write := f.Write
			f.Write = func(file *os.File, b []byte) error {
				if int64(len(b)) > free.Load() {
					return &fs.PathError{Op: "write", Path: file.Name(), Err: syscall.ENOSPC}
				}
				return write(file, b)
			}
		})
		run(t, w)
		free.Store(10) // the one byte of a probe fits
		if _, err := w.Deliver(t.Context(), delivery(t, ids[0], "one")); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("Deliver = %v, want no room", err)
		}
		for _, after := range []time.Duration{0, 5*time.Minute + time.Second, 5 * time.Minute} {
			time.Sleep(after)
			if first, active := folders(alerts); !active || first != filepath.Dir(video) {
				t.Errorf("%v later the condition names %q, %v; want the folder", after, first, active)
			}
		}
		facts, _ := alerts.facts(status.CodeMediaFolder, "")
		if got := string(facts[status.FactReason]); got != `"full"` {
			t.Errorf("the reason is %s, want full", got)
		}
		if inv, err := w.List(t.Context(), ids[0], mediawrite.ListOptions{}); err != nil || !inv.Unwritable {
			t.Errorf("List = %+v, %v; want the folder to refuse files and still be read", inv, err)
		}
		if alerts.rootDown(root) {
			t.Error("the whole share counts as away")
		}
		free.Store(1 << 20)
		time.Sleep(5*time.Minute + time.Second)
		if _, active := folders(alerts); active {
			t.Error("the condition stays once there is room again")
		}
		if left, err := os.ReadDir(filepath.Dir(video)); err != nil || len(left) != 1 {
			t.Errorf("beside the video lie %v (%v), want nothing of the looks", left, err)
		}
	})
}
