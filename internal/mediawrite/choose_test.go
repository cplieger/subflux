package mediawrite_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/mediawrite"
)

// TestChoose: a person says which of two equal files is the one subflux wrote, or that none
// is. Its timing's text goes along, the other files are the person's, and no file changes.
func TestChoose(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		to      string
		prepare func(t *testing.T, dir string)
		want    error
		records []string
	}{
		"one of them":              {to: "E01.en.2.srt", records: []string{"E01.en.2.srt"}},
		"none of them":             {to: "", records: nil},
		"a file with another text": {to: "E01.de.srt", want: mediawrite.ErrExpectation, records: []string{"E01.en.srt"}},
		"a file that is not there": {to: "E01.en.c.srt", want: mediawrite.ErrExpectation, records: []string{"E01.en.srt"}},
		"a path out of the folder": {to: "../E01.en.2.srt", want: mediawrite.ErrExpectation, records: []string{"E01.en.srt"}},
		"the chosen one changed since": {to: "E01.en.2.srt", want: mediawrite.ErrExpectation, records: []string{"E01.en.srt"}, prepare: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, "E01.en.2.srt"), srtOf("edited"))
		}},
		"the old name is back": {to: "", want: mediawrite.ErrExpectation, records: []string{"E01.en.srt"}, prepare: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := filepath.Join(t.TempDir(), "b")
			dir, store := filepath.Join(b, "Show"), openStore(t)
			video := filepath.Join(dir, "E01.mkv")
			writeFile(t, video, "video")
			insts, keys := seedKeys(t, store, video)
			landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
			writeFile(t, filepath.Join(dir, "E01.de.srt"), srtOf("another"))
			writeFile(t, filepath.Join(dir, "E01.en.2.srt"), srtOf("ours"))
			if err := os.Rename(filepath.Join(dir, "E01.en.srt"), filepath.Join(dir, "E01.eng.srt")); err != nil {
				t.Fatal(err)
			}
			w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
			run(t, w)
			inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{})
			if err != nil || len(inv.Unclear) != 1 {
				t.Fatalf("List = %+v, %v, want one unclear", inv.Unclear, err)
			}
			if c.prepare != nil {
				c.prepare(t, dir)
			}
			before := contents(t, dir)
			u := inv.Unclear[0]
			older := u.Expect
			older.Generation++
			if err := w.Choose(t.Context(), u.File, older, c.to); !errors.Is(err, mediawrite.ErrExpectation) {
				t.Errorf("with another version = %v, want ErrExpectation", err)
			}
			if err := w.Choose(t.Context(), u.File, u.Expect, c.to); !errors.Is(err, c.want) {
				t.Errorf("Choose = %v, want %v", err, c.want)
			}
			if got := recordNames(t, store, insts[0]); !slices.Equal(got, c.records) {
				t.Errorf("records = %q, want %q", got, c.records)
			}
			for _, r := range c.records {
				if _, found, err := store.Baseline(t.Context(), insts[0], r); err != nil || !found {
					t.Errorf("the text before the timing of %s: %v, %v, want it kept", r, found, err)
				}
			}
			if after := contents(t, dir); !maps.Equal(after, before) {
				t.Errorf("the files were %q and are %q, want none touched", before, after)
			}
			if c.want != nil {
				return
			}
			inv, err = w.List(t.Context(), insts[0], mediawrite.ListOptions{})
			if err != nil || len(inv.Unclear) != 0 || len(inv.Files) != 3 {
				t.Fatalf("List after it = %q, %d unclear, %v, want three files and nothing unclear", names(inv), len(inv.Unclear), err)
			}
			for _, f := range inv.Files {
				if f.Managed != (f.Name == c.to) {
					t.Errorf("%s is subflux's: %v, want only %q", f.Name, f.Managed, c.to)
				}
			}
		})
	}
}

// TestChooseNoneOfTwo: two subtitles of subflux had the same text, and one file has it now.
// It is the person's, so neither takes it, and a third one that is where it was stays.
func TestChooseNoneOfTwo(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir, store := filepath.Join(b, "Show"), openStore(t)
	video := filepath.Join(dir, "E01.mkv")
	writeFile(t, video, "video")
	insts, keys := seedKeys(t, store, video)
	for _, name := range []string{"E01.en.srt", "E01.en.2.srt", "E01.en.3.srt"} {
		landRecord(t, store, insts[0], keys[0], filepath.Join(dir, name), srtOf("ours"))
	}
	if err := errors.Join(os.Rename(filepath.Join(dir, "E01.en.srt"), filepath.Join(dir, "E01.eng.srt")), os.Remove(filepath.Join(dir, "E01.en.2.srt"))); err != nil {
		t.Fatal(err)
	}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)
	inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{})
	if err != nil || len(inv.Unclear) != 2 {
		t.Fatalf("List = %+v, %v, want two unclear", inv.Unclear, err)
	}
	if err := w.Choose(t.Context(), inv.Unclear[0].File, inv.Unclear[0].Expect, ""); err != nil {
		t.Fatal(err)
	}
	inv, err = w.List(t.Context(), insts[0], mediawrite.ListOptions{})
	if err != nil || len(inv.Unclear) != 0 {
		t.Fatalf("List after it = %+v, %v, want nothing unclear", inv.Unclear, err)
	}
	for _, f := range inv.Files {
		if f.Managed != (f.Name == "E01.en.3.srt") {
			t.Errorf("%s is subflux's: %v, want only the one that stayed", f.Name, f.Managed)
		}
	}
}

// contents are the files of dir by their names.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		out[e.Name()] = readFile(t, filepath.Join(dir, e.Name()))
	}
	return out
}
