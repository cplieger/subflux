package disk

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

func (h *home) look() *Folder {
	h.t.Helper()
	f, err := h.disk.Look(h.t.Context(), h.folder)
	h.must(err)
	return f
}

// beside tells what lies beside a video, each as "name lang/kind of whom".
func (h *home) beside(f *Folder, video string) []string {
	h.t.Helper()
	b := f.Videos[filepath.Join(h.folder, video)]
	if b == nil {
		h.t.Fatalf("no video %s in %v", video, f.Videos)
	}
	var out []string
	for _, s := range b.Files {
		line := filepath.Base(s.Path) + " " + s.Lang
		if s.Kind != "" {
			line += "/" + s.Kind
		}
		if s.Ours != nil {
			line += " ours"
		}
		if s.Maybe {
			line += " maybe"
		}
		if s.Waits {
			line += " waits"
		}
		out = append(out, line)
	}
	for _, s := range b.Lost {
		out = append(out, "lost "+filepath.Base(s.Path))
	}
	return out
}

func (h *home) wantBeside(video string, want ...string) {
	h.t.Helper()
	for _, again := range []string{"", ", the second time"} { // a look finds what it left
		if got := h.beside(h.look(), video); !slices.Equal(got, want) {
			h.t.Errorf("beside %s%s: %q, want %q", video, again, got, want)
		}
	}
}

func (h *home) rename(from, to string) {
	h.t.Helper()
	h.must(os.Rename(filepath.Join(h.folder, from), filepath.Join(h.folder, to)))
}

func TestWhatLiesBesideAVideo(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	for _, name := range []string{"a.en.srt", "a.en.sdh.forced.srt", "a.pt-BR.sdh.ass", "a.sub", "a.commentary.srt", "a.nfo", "c.en.srt", "b.en.srt", "a.extended.mkv", "a.extended.de.srt"} {
		h.write(name, "of somebody")
	}
	h.must(os.Mkdir(filepath.Join(h.folder, "a.it.srt"), 0o755))
	h.wantBeside("a.mkv", "a.commentary.srt ", "a.en.sdh.forced.srt en/forced", "a.en.srt en", "a.fr.srt fr ours", "a.pt-BR.sdh.ass pt-BR/sdh", "a.sub ")
	h.wantBeside("a.extended.mkv", "a.extended.de.srt de")
	h.wantBeside("b.mkv", "b.en.srt en")
	if v := h.look().Videos[h.video].Version; !v.Same(h.version()) {
		t.Errorf("version %+v, want %+v", v, h.version())
	}
}

func TestARecordFollowsItsFile(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(h *home)
		of   string
		want []string
	}{
		{"another name", func(h *home) { h.rename("a.fr.srt", "a.fre.2.srt") }, "a.mkv", []string{"a.fre.2.srt fr ours"}},
		{"a name that says another language", func(h *home) { h.rename("a.fr.srt", "a.en.srt") }, "a.mkv", []string{"a.en.srt fr ours"}},
		{"with its video", func(h *home) { h.rename("a.mkv", "new.mkv"); h.rename("a.fr.srt", "new.fr.srt") }, "new.mkv", []string{"new.fr.srt fr ours"}},
		{"another container", func(h *home) { h.rename("a.mkv", "a.mp4") }, "a.mp4", []string{"a.fr.srt fr ours"}},
		{"to another video", func(h *home) { h.rename("a.fr.srt", "b.fr.srt") }, "b.mkv", []string{"b.fr.srt fr ours"}},
		{"two names changed places", func(h *home) {
			h.write("a.en.srt", "theirs")
			h.rename("a.fr.srt", "x")
			h.rename("a.en.srt", "a.fr.srt")
			h.rename("x", "a.en.srt")
		}, "a.mkv", []string{"a.en.srt fr ours", "a.fr.srt fr"}},
		{"two of ours changed places", func(h *home) {
			p := h.saving("two")
			p.Path = filepath.Join(h.folder, "a.en.srt")
			p.After.Path, p.After.Lang = p.Path, "en"
			h.must(h.do(p))
			h.rename("a.fr.srt", "x")
			h.rename("a.en.srt", "a.fr.srt")
			h.rename("x", "a.en.srt")
		}, "a.mkv", []string{"a.en.srt fr ours", "a.fr.srt en ours"}},
		{"touched only", func(h *home) { h.must(os.Chtimes(h.ours, time.Now(), time.Now().Add(-time.Hour))) }, "a.mkv", []string{"a.fr.srt fr ours"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t)
			h.must(h.do(h.saving("un")))
			h.look()
			c.do(h)
			h.wantBeside(c.of, c.want...)
		})
	}
}

func TestWhatIsNotCertainIsLost(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	h.rename("a.fr.srt", "a.fr.2.srt")
	h.write("a.fr.3.srt", "un")
	h.wantBeside("a.mkv", "a.fr.2.srt fr maybe", "a.fr.3.srt fr maybe", "lost a.fr.srt")

	// One of them goes: now it is certain.
	h.must(os.Remove(filepath.Join(h.folder, "a.fr.2.srt")))
	h.wantBeside("a.mkv", "a.fr.3.srt fr ours")

	// A name that belongs to no video is not beside one.
	h.rename("a.fr.3.srt", "French.srt")
	h.wantBeside("a.mkv", "lost a.fr.3.srt")
	h.rename("French.srt", "a.fr.3.srt")
	h.wantBeside("a.mkv", "a.fr.3.srt fr ours")
}

func TestWhatOthersRemovedOrChangedIsForgotten(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	h.look()
	h.write("a.fr.srt", "eu") // as long as before, like one that was shifted
	h.must(os.Chtimes(h.ours, time.Now(), time.Now().Add(time.Second)))
	h.wantBeside("a.mkv", "a.fr.srt fr")
	h.wantRecord("")

	h.must(os.Remove(h.ours))
	h.must(h.do(h.saving("deux")))
	h.must(os.Remove(h.ours))
	h.wantBeside("a.mkv")
	h.wantRecord("")
	if got := h.told(); !slices.Equal(got, []string{lookRemoved, "saved", lookChanged, "saved"}) {
		t.Errorf("history %q", got)
	}
}

func TestNothingIsConcludedFromADiskThatIsAway(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	for name, folder := range map[string]string{"the media folder": h.media, "the folder of the series": h.folder} {
		h.must(os.Rename(folder, folder+".away"))
		h.must(os.Mkdir(folder, 0o755)) // what a disk leaves that is not mounted
		if _, err := h.disk.Look(t.Context(), h.folder); !errors.Is(err, ErrAway) {
			t.Errorf("%s: %v, want ErrAway", name, err)
		}
		if err := h.do(h.saving2("deux", store.Version{})); !errors.Is(err, ErrWaits) {
			t.Errorf("%s: a save says %v, want ErrWaits", name, err)
		}
		h.must(os.Remove(folder))
		h.must(os.Rename(folder+".away", folder))
		if _, err := h.disk.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	h.wantRecord("un")
	h.wantBeside("a.mkv", "a.fr.srt fr ours")
}

// saving2 is a plan for a second French subtitle, for a video that cannot be read.
func (h *home) saving2(text string, v store.Version) *store.Plan {
	p := &store.Plan{Job: store.Save, Video: h.video, For: first(), Text: []byte(text), At: time.Now()}
	p.Path, p.SHA256 = filepath.Join(h.folder, "a.fr.2.srt"), Sum(p.Text)
	p.After = &store.Subtitle{Path: p.Path, Video: h.video, SHA256: p.SHA256, Size: int64(len(text)), Version: v}
	p.After.Lang = "fr"
	return p
}

func TestAWholeFolderMoves(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	old := h.folder
	h.folder = filepath.Join(h.media, "Show (2020)")

	// A copy of the folder is not our file, wherever the first one lies.
	h.must(os.CopyFS(h.folder, os.DirFS(old)))
	h.wantBeside("a.mkv", "a.fr.srt fr")

	h.must(os.RemoveAll(old))
	if _, err := h.disk.Look(t.Context(), old); !errors.Is(err, ErrVideoGone) {
		t.Fatal(err)
	}
	h.wantBeside("a.mkv", "a.fr.srt fr ours")
}

func TestTwoVideosWithOneName(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	h.write("a.mp4", "another")
	h.wantBeside("a.mkv", "a.fr.srt fr ours")
	h.wantBeside("a.mp4", "a.fr.srt fr ours")
	f := h.look()
	for path, b := range f.Videos {
		if want := !strings.HasSuffix(path, "b.mkv"); b.Shared != want {
			t.Errorf("%s: shared %v, want %v", filepath.Base(path), b.Shared, want)
		}
	}
	h.wantRecord("un") // of the video it was saved for
}

func TestALetterWithItsAccentApart(t *testing.T) {
	h := newHome(t)
	h.write("Amélie.mkv", "video")                 // one sign
	h.write("Ame\u0301lie.fr.srt", "of a Mac")     // two
	h.write("Ame\u0301lie 2.mkv", "video")         // two
	h.write("Amélie 2.fr.srt", "of somebody else") // one
	h.wantBeside("Amélie.mkv", "Ame\u0301lie.fr.srt fr")
	h.wantBeside("Ame\u0301lie 2.mkv", "Amélie 2.fr.srt fr")
}

func TestAWaitingChangeIsLeftAlone(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("un")))
	h.look()
	if at, _ := h.kill(2, func() { _ = h.do(h.retiming("un", "deux")) }); at != "published" {
		t.Fatalf("killed at %q", at)
	}
	h.wantBeside("a.mkv", "a.fr.srt fr ours waits")
	h.wantRecord("un")
	if n, err := h.disk.Settle(t.Context()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	h.wantRecord("deux")
	h.wantBeside("a.mkv", "a.fr.srt fr ours")
}

func TestAFreeName(t *testing.T) {
	h := newHome(t)
	fr, _ := language.Parse("fr")
	n := subtitlefile.Name{Tag: fr, Ext: subtitlefile.ExtSRT}
	for _, want := range []string{"a.fr.srt", "a.fr.2.srt", "a.fr.3.srt"} {
		got, err := h.look().Free(h.video, n)
		if err != nil || got != filepath.Join(h.folder, want) {
			t.Errorf("free is %q, %v; want %s", got, err, want)
		}
		h.write(strings.Replace(want, "fr", "FR", 1), "theirs") // the same name on some network disks
	}
}

func TestTheLeftoverOfAKilledWriteGoes(t *testing.T) {
	h := newHome(t)
	h.write(".atomicfile-123.tmp", "half")
	h.write("a.tmp", "theirs")
	h.look()
	h.wantFiles(".atomicfile-123.tmp=half", "a.tmp=theirs") // it may be in use
	old := time.Now().Add(-2 * time.Hour)
	h.must(os.Chtimes(filepath.Join(h.folder, ".atomicfile-123.tmp"), old, old))
	h.look()
	h.wantFiles("a.tmp=theirs")
}
