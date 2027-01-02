package mediawrite_test

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// TestVideoFolderSaysWhy: a folder without rights and a video that has gone each
// have their own error from every call the API makes.
func TestVideoFolderSaysWhy(t *testing.T) {
	for what, c := range map[string]struct {
		opens error // what opening the folder answers, nil for what is there
		want  error
	}{
		"no right to read the folder": {opens: &os.PathError{Op: "open", Path: "MARKER", Err: syscall.EACCES}, want: mediawrite.ErrDenied},
		"a read-only mount":           {opens: &os.PathError{Op: "open", Path: "MARKER", Err: syscall.EROFS}, want: mediawrite.ErrDenied},
		"the folder has gone":         {opens: &os.PathError{Op: "open", Path: "MARKER", Err: syscall.ENOENT}, want: mediawrite.ErrVideoGone},
		"the video has gone":          {want: mediawrite.ErrVideoGone},
	} {
		t.Run(what, func(t *testing.T) {
			root := t.TempDir()
			video := filepath.Join(root, "Show", "S01E03.mkv")
			writeFile(t, filepath.Join(root, "keep"), "x")
			writeFile(t, filepath.Join(root, "Show", "S01E03.en.srt"), srtOf("en"))
			store := openStore(t)
			inst := seed(t, store, video)[0]
			w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root)}, func(f *mediawrite.Faults) {
				if c.opens != nil {
					f.OpenDir = func(*os.Root, string) (*os.Root, error) { return nil, c.opens }
				}
			})
			run(t, w)
			ref, err := mediawrite.DecodeRef(inst, "S01E03.en.srt")
			if err != nil {
				t.Fatal(err)
			}
			seen := mediawrite.Expectation{SHA256: sha256.Sum256([]byte(srtOf("en")))}
			for call, err := range map[string]error{
				"List":      second(w.List(t.Context(), inst, mediawrite.ListOptions{})),
				"Current":   second(w.Current(t.Context(), ref, seen)),
				"Retime":    second(w.Retime(t.Context(), ref, seen, timing.Shift{Ms: 1}, nil, statedb.VideoStamp{}, 0)),
				"Delete":    w.Delete(t.Context(), ref, seen),
				"OpenVideo": second(w.OpenVideo(t.Context(), inst)),
			} {
				if !errors.Is(err, c.want) {
					t.Errorf("%s = %v, want %v", call, err, c.want)
				}
			}
		})
	}
}

// TestRefusedWriteIsOver: a removal and a retime the folder refuses leave the file
// as it is and nothing to finish later.
func TestRefusedWriteIsOver(t *testing.T) {
	root := t.TempDir()
	video := filepath.Join(root, "S01E03.mkv")
	writeFile(t, video, "video")
	writeFile(t, filepath.Join(root, "S01E03.en.srt"), srtOf("en"))
	store := openStore(t)
	inst := seed(t, store, video)[0]
	refused := &os.PathError{Op: "unlinkat", Path: "MARKER", Err: syscall.EACCES}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(root)}, func(f *mediawrite.Faults) {
		remove := f.Remove
		f.Remove = func(dir *os.Root, name string) error {
			if name == "S01E03.en.srt" {
				return refused
			}
			return remove(dir, name)
		}
		f.Rename = func(*os.Root, string, string) error { return refused }
	})
	run(t, w)
	ref, err := mediawrite.DecodeRef(inst, "S01E03.en.srt")
	if err != nil {
		t.Fatal(err)
	}
	seen := mediawrite.Expectation{SHA256: sha256.Sum256([]byte(srtOf("en")))}
	for call, err := range map[string]error{"Delete": w.Delete(t.Context(), ref, seen), "Retime": second(w.Retime(t.Context(), ref, seen, timing.Shift{Ms: 1000}, nil, statedb.VideoStamp{}, 0))} {
		if !errors.Is(err, mediawrite.ErrDenied) {
			t.Errorf("%s = %v, want %v", call, err, mediawrite.ErrDenied)
		}
	}
	inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil || len(inv.Writing) != 0 || len(inv.Files) != 1 || inv.Files[0].Expect != seen {
		t.Errorf("afterwards: %+v, %v; want the file as it was and no write under way", inv, err)
	}
}

func second[T any](_ T, err error) error { return err }
