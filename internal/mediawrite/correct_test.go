package mediawrite_test

import (
	"errors"
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/cplieger/subflux/internal/mediawrite"
)

// TestCorrectReplacesNothing: whatever a share can do, the better name of somebody
// else's file is left alone, and a crash between the two steps of a hard link is made
// good by asking again.
func TestCorrectReplacesNothing(t *testing.T) {
	t.Parallel()
	noRename := func(f *mediawrite.Faults) {
		f.RenameNoReplace = func(*os.File, string, string) error { return syscall.EINVAL }
	}
	for _, c := range []struct {
		name   string
		faults func(*mediawrite.Faults)
		taken  bool // somebody has the better name
		half   bool // both names stand for the one file
		want   error
		after  []string
	}{
		{name: "a rename", after: []string{"S01E01.mkv", "S01E01.pt-BR.srt"}},
		{name: "a rename, the name taken", taken: true, want: mediawrite.ErrNameContended, after: []string{"S01E01.mkv", "S01E01.pob.srt", "S01E01.pt-BR.srt"}},
		{name: "a hard link", faults: noRename, after: []string{"S01E01.mkv", "S01E01.pt-BR.srt"}},
		{name: "a hard link, the name taken", faults: noRename, taken: true, want: mediawrite.ErrNameContended, after: []string{"S01E01.mkv", "S01E01.pob.srt", "S01E01.pt-BR.srt"}},
		{name: "a hard link that a crash cut short", faults: noRename, half: true, after: []string{"S01E01.mkv", "S01E01.pt-BR.srt"}},
		{name: "neither", faults: func(f *mediawrite.Faults) {
			noRename(f)
			f.Link = func(*os.Root, string, string) error { return syscall.EPERM }
		}, want: mediawrite.ErrRenameUnsafe, after: []string{"S01E01.mkv", "S01E01.pob.srt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			l := newLibrary(t, enOnly, mediawrite.Deps{}, c.faults)
			writeFile(t, l.path("S01E01.pob.srt"), "ours")
			switch better := l.path("S01E01.pt-BR.srt"); {
			case c.taken:
				writeFile(t, better, "somebody's")
			case c.half:
				if err := os.Link(l.path("S01E01.pob.srt"), better); err != nil {
					t.Fatal(err)
				}
			}
			f := l.named(t, "S01E01.pob.srt")
			name, err := l.w.Correct(t.Context(), f.File, f.Expect)
			if !errors.Is(err, c.want) || c.want == nil && (err != nil || name != "S01E01.pt-BR.srt") {
				t.Errorf("Correct = %q, %v; want %v", name, err, c.want)
			}
			if got := dirNames(t, l.dir); !slices.Equal(got, c.after) {
				t.Errorf("in the folder are %q, want %q", got, c.after)
			}
			want := map[bool]string{true: "somebody's", false: "ours"}[c.taken]
			if b, err := os.ReadFile(l.path("S01E01.pt-BR.srt")); c.want != mediawrite.ErrRenameUnsafe && (err != nil || string(b) != want) {
				t.Errorf("the better name holds %q, %v; want %q", b, err, want)
			}
		})
	}
}

// TestCorrectKeepsTheOwner: a name that would make the file another video's subtitle is
// no better name.
func TestCorrectKeepsTheOwner(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, enOnly, mediawrite.Deps{}, nil)
	writeFile(t, l.path("S01E01.pt-BR.mkv"), "another video")
	writeFile(t, l.path("S01E01.pob.hi.srt"), "ours")
	f := l.named(t, "S01E01.pob.hi.srt")
	if f.Better != "" {
		t.Errorf("the better name is %q, which belongs to the other video", f.Better)
	}
	if name, err := l.w.Correct(t.Context(), f.File, f.Expect); !errors.Is(err, mediawrite.ErrNameFine) {
		t.Errorf("Correct = %q, %v; want ErrNameFine", name, err)
	}
}

// TestCorrectTakesTheRecordAlong: the record of a file goes with it, though a copy with
// the same text lies beside it.
func TestCorrectTakesTheRecordAlong(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, enOnly, mediawrite.Deps{}, nil)
	rec := landRecordAs(t, l.store, l.inst, l.key, l.path("S01E01.pob.srt"), srtOf("hello"), mustTag("pt-BR"))
	writeFile(t, l.path("S01E01.pt-BR.2.srt"), srtOf("hello"))
	if _, err := l.w.Correct(t.Context(), mediawrite.RefOf(rec), expectOf(rec)); err != nil {
		t.Fatal(err)
	}
	if got := recordNames(t, l.store, l.inst); !slices.Equal(got, []string{"S01E01.pt-BR.srt"}) {
		t.Errorf("records of %q, want the corrected file's", got)
	}
}

// named is the library's file name as List reads it.
func (l *library) named(t *testing.T, name string) mediawrite.Found {
	t.Helper()
	inv, err := l.w.List(t.Context(), l.inst, mediawrite.ListOptions{UnmanagedExpect: true})
	i := slices.IndexFunc(inv.Files, func(f mediawrite.Found) bool { return f.Name == name })
	if err != nil || i < 0 {
		t.Fatalf("List = %+v, %v; want %s among them", inv, err, name)
	}
	return inv.Files[i]
}
