package disk

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/subflux/internal/store"
)

// home is a media folder with one series: a.mkv holds 1x01, b.mkv 1x02.
type home struct {
	t      *testing.T
	disk   *Disk
	store  *store.Store
	media  string
	folder string
	video  string
	ours   string // where its French subtitle belongs
	data   string
}

func newHome(t *testing.T) *home {
	t.Helper()
	h := &home{t: t, media: filepath.Join(t.TempDir(), "tv"), data: filepath.Join(t.TempDir(), "subflux.db")}
	h.folder = filepath.Join(h.media, "Show")
	h.video, h.ours = filepath.Join(h.folder, "a.mkv"), filepath.Join(h.folder, "a.fr.srt")
	h.must(os.MkdirAll(h.folder, 0o755))
	h.write("a.mkv", "video a")
	h.write("b.mkv", "video b")
	h.start()
	h.read(1)
	return h
}

func (h *home) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *home) write(name, text string) {
	h.t.Helper()
	h.must(os.WriteFile(filepath.Join(h.folder, name), []byte(text), 0o644))
}

// start opens the memory and the disk, as the app does.
func (h *home) start() {
	h.t.Helper()
	st, err := store.Open(h.t.Context(), h.data, bolttable.Options{})
	h.must(err)
	h.store = st
	h.disk = New(st, func() []string { return []string{h.media} }, slog.New(slog.DiscardHandler))
	h.t.Cleanup(func() { _ = st.Close(h.t.Context()) })
}

// read takes a reading in which a.mkv is the episode with this number.
func (h *home) read(episode int) {
	h.t.Helper()
	t := store.Title{Inner: "1", ID: store.SeriesID(5), Folder: h.folder, Name: "Show", Files: map[string]store.File{"a": {Path: h.video, Size: 7}}}
	e := store.Listed{File: "a", TVDB: uint64(episode)}
	e.Season, e.Number = 1, episode
	t.Episodes = []store.Listed{e}
	_, err := h.store.Take(h.t.Context(), store.Reading{Source: "sonarr", Titles: []store.Title{t}, Whole: true})
	h.must(err)
}

func (h *home) version() store.Version {
	h.t.Helper()
	f, v, err := h.disk.Open(h.video)
	h.must(err)
	h.must(f.Close())
	return v
}

func first() []store.Of {
	o := store.Of{TVDB: 1}
	o.Title, o.Season, o.Number = store.SeriesID(5), 1, 1
	return []store.Of{o}
}

// saving is a plan to save text as the French subtitle of a.mkv.
func (h *home) saving(text string) *store.Plan {
	h.t.Helper()
	p := &store.Plan{Job: store.Save, Video: h.video, For: first(), Text: []byte(text), At: time.Now()}
	p.Path, p.SHA256 = h.ours, Sum(p.Text)
	p.After = &store.Subtitle{Path: p.Path, Video: h.video, SHA256: p.SHA256, Size: int64(len(text)), Version: h.version(), Lang: "fr"}
	p.Tell = []store.Event{{At: time.Now(), What: "saved", Of: p.For}}
	p.Failed = []store.Event{{At: time.Now(), What: "not_saved", Of: p.For}}
	return p
}

func (h *home) retiming(was, text string) *store.Plan {
	p := h.saving(text)
	p.Job, p.SHA256, p.For, p.Tell, p.Failed = store.Retime, Sum([]byte(was)), nil, nil, nil
	return p
}

func (h *home) deleting(was string) *store.Plan {
	p := &store.Plan{Job: store.Delete, Video: h.video}
	p.Path, p.SHA256 = h.ours, Sum([]byte(was))
	return p
}

func (h *home) do(p *store.Plan) error { return h.disk.Do(h.t.Context(), p) }

// files are the names beside the videos with their content, less the videos.
func (h *home) files() []string {
	h.t.Helper()
	list, err := os.ReadDir(h.folder)
	h.must(err)
	var out []string
	for _, e := range list {
		if strings.HasSuffix(e.Name(), ".mkv") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(h.folder, e.Name()))
		h.must(err)
		out = append(out, e.Name()+"="+string(b))
	}
	return out
}

func (h *home) wantFiles(want ...string) {
	h.t.Helper()
	if got := h.files(); !slices.Equal(got, want) {
		h.t.Errorf("files %q, want %q", got, want)
	}
}

// records are our records of a.mkv, "name=sum of what" by the texts given.
func (h *home) records() []store.Subtitle {
	h.t.Helper()
	list, err := h.store.SubtitlesIn(h.t.Context(), filepath.Dir(h.video))
	h.must(err)
	return list
}

func (h *home) wantRecord(text string) {
	h.t.Helper()
	list := h.records()
	switch {
	case text == "" && len(list) == 0:
	case len(list) == 1 && list[0].SHA256 == Sum([]byte(text)):
	default:
		h.t.Errorf("records %+v, want one of %q", list, text)
	}
}

func (h *home) wantNoPlans() {
	h.t.Helper()
	list, err := h.store.Plans(h.t.Context())
	if err != nil || len(list) != 0 {
		h.t.Errorf("plans left %+v, %v", list, err)
	}
}

func (h *home) told() []string {
	h.t.Helper()
	list, err := h.store.History(h.t.Context(), store.SeriesID(5), 99)
	h.must(err)
	var out []string
	for _, e := range list {
		out = append(out, e.What)
	}
	return out
}

func TestASave(t *testing.T) {
	h := newHome(t)
	h.must(os.Chmod(h.video, 0o640))
	h.must(h.do(h.saving("bonjour")))
	h.wantFiles("a.fr.srt=bonjour")
	h.wantRecord("bonjour")
	h.wantNoPlans()
	if info, err := os.Stat(h.ours); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("rights %v, %v; want those of the video", info.Mode(), err)
	}
	if got := h.told(); !slices.Equal(got, []string{"saved"}) {
		t.Errorf("history %q", got)
	}
}

func TestARetimeAndADelete(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("one")))
	h.must(h.do(h.retiming("one", "two")))
	h.wantFiles("a.fr.srt=two")
	h.wantRecord("two")
	h.must(h.do(h.deleting("two")))
	h.wantFiles()
	h.wantRecord("")
	h.wantNoPlans()
}

// A file somebody else wrote, or changed, is theirs.
func TestWhatIsNotOursStays(t *testing.T) {
	t.Run("a name that is taken", func(t *testing.T) {
		h := newHome(t)
		h.disk.step = func(at string) {
			if at == "staged" { // at the last moment
				h.write("a.fr.srt", "theirs")
			}
		}
		if err := h.do(h.saving("ours")); !errors.Is(err, ErrTaken) {
			t.Errorf("%v, want ErrTaken", err)
		}
		h.wantFiles("a.fr.srt=theirs")
		h.wantRecord("")
		h.wantNoPlans()
		if got := h.told(); !slices.Equal(got, []string{"not_saved"}) {
			t.Errorf("history %q", got)
		}
	})
	t.Run("a link", func(t *testing.T) {
		h := newHome(t)
		h.must(os.Symlink("elsewhere", h.ours))
		if err := h.do(h.saving("ours")); !errors.Is(err, ErrTaken) {
			t.Errorf("%v, want ErrTaken", err)
		}
	})
	t.Run("edited before a retime or a delete", func(t *testing.T) {
		h := newHome(t)
		h.must(h.do(h.saving("one")))
		h.write("a.fr.srt", "edited")
		if err := h.do(h.retiming("one", "two")); !errors.Is(err, ErrChanged) {
			t.Errorf("retime: %v, want ErrChanged", err)
		}
		if err := h.do(h.deleting("one")); !errors.Is(err, ErrChanged) {
			t.Errorf("delete: %v, want ErrChanged", err)
		}
		h.wantFiles("a.fr.srt=edited")
		h.wantNoPlans()
	})
	t.Run("edited before it is replaced", func(t *testing.T) {
		h := newHome(t)
		h.must(h.do(h.saving("one")))
		h.write("a.fr.srt", "edited")
		p := h.saving("better")
		p.Removes = []store.Must{{Path: h.ours, SHA256: Sum([]byte("one"))}}
		if err := h.do(p); !errors.Is(err, ErrTaken) {
			t.Errorf("%v, want ErrTaken", err)
		}
		h.wantFiles("a.fr.srt=edited")
	})
}

func TestABetterOneReplacesOurs(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("one")))
	second := h.saving("other")
	second.Path = filepath.Join(h.folder, "a.fr.2.srt")
	second.After.Path = second.Path
	h.must(h.do(second))
	h.write("a.en.srt", "theirs")
	p := h.saving("better")
	p.Removes = []store.Must{{Path: h.ours, SHA256: Sum([]byte("one"))}, {Path: second.Path, SHA256: Sum([]byte("other"))}, {Path: filepath.Join(h.folder, "a.en.srt"), SHA256: "not what is there"}}
	h.must(h.do(p))
	h.wantFiles("a.en.srt=theirs", "a.fr.srt=better")
	h.wantRecord("better")
}

// Rule 28: the world can change between the choice and the file.
func TestTheVideoIsAnotherOne(t *testing.T) {
	t.Run("replaced", func(t *testing.T) {
		h := newHome(t)
		p := h.saving("one")
		h.write("a.mkv", "a better video")
		if err := h.do(p); !errors.Is(err, ErrOtherVideo) {
			t.Errorf("%v, want ErrOtherVideo", err)
		}
		h.wantFiles()
		h.wantNoPlans()
	})
	t.Run("gone", func(t *testing.T) {
		h := newHome(t)
		p := h.saving("one")
		h.must(os.Remove(h.video))
		if err := h.do(p); !errors.Is(err, ErrVideoGone) {
			t.Errorf("%v, want ErrVideoGone", err)
		}
		h.wantFiles()
	})
	t.Run("another episode since the plan was written", func(t *testing.T) {
		h := newHome(t)
		h.disk.step = func(s string) {
			if s == "begun" {
				h.read(2)
			}
		}
		if err := h.do(h.saving("one")); !errors.Is(err, store.ErrOtherEpisode) {
			t.Errorf("%v, want ErrOtherEpisode", err)
		}
		h.wantFiles()
		h.wantNoPlans()
	})
}

type killed struct{ at string }

// kill runs do and ends the app at the nth step. It is false when there are fewer.
func (h *home) kill(n int, do func()) (at string, was bool) {
	h.t.Helper()
	h.disk.step = func(s string) {
		if n--; n == 0 {
			panic(killed{s})
		}
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				k, ok := r.(killed)
				if !ok {
					panic(r)
				}
				at, was = k.at, true
			}
		}()
		do()
	}()
	h.must(h.store.Close(h.t.Context()))
	h.start()
	return at, was
}

// Rule 1: whatever the moment of a kill, the next start makes it whole.
func TestAKillAtEveryStep(t *testing.T) {
	for _, job := range []struct {
		name   string
		before func(h *home)
		plan   func(h *home) *store.Plan
		files  []string
		record string
	}{
		{"a save", func(*home) {}, func(h *home) *store.Plan { return h.saving("one") }, []string{"a.fr.srt=one"}, "one"},
		{"a replacement", func(h *home) { h.must(h.do(h.saving("one"))) }, func(h *home) *store.Plan {
			p := h.saving("better")
			p.Removes = []store.Must{{Path: h.ours, SHA256: Sum([]byte("one"))}}
			return p
		}, []string{"a.fr.srt=better"}, "better"},
		{"a retime", func(h *home) { h.must(h.do(h.saving("one"))) }, func(h *home) *store.Plan { return h.retiming("one", "two") }, []string{"a.fr.srt=two"}, "two"},
		{"a delete", func(h *home) { h.must(h.do(h.saving("one"))) }, func(h *home) *store.Plan { return h.deleting("one") }, nil, ""},
	} {
		t.Run(job.name, func(t *testing.T) {
			steps := []string{}
			for n := 1; ; n++ {
				h := newHome(t)
				job.before(h)
				p := job.plan(h)
				at, was := h.kill(n, func() { _ = h.do(p) })
				if !was {
					break
				}
				steps = append(steps, at)
				// A second kill during the repair must do no harm either.
				h.kill(1, func() { _, _ = h.disk.Settle(t.Context()) })
				if waiting, err := h.disk.Settle(t.Context()); waiting != 0 || err != nil {
					t.Errorf("killed at %s: %d wait, %v", at, waiting, err)
				}
				h.wantFiles(job.files...)
				h.wantRecord(job.record)
				h.wantNoPlans()
				if t.Failed() {
					t.Fatalf("killed at step %d, %s", n, at)
				}
			}
			if len(steps) < 3 {
				t.Errorf("only %q were tried", steps)
			}
			t.Log(steps)
		})
	}
}

// Rules 12 and 30: a disk that is not there or does not let us is waited for, and
// the download is kept.
func TestAChangeWaitsForTheDisk(t *testing.T) {
	wait := func(t *testing.T, h *home, p *store.Plan) {
		t.Helper()
		if err := h.do(p); !errors.Is(err, ErrWaits) {
			t.Fatalf("%v, want ErrWaits", err)
		}
		if n, err := h.disk.Settle(t.Context()); n != 1 || err != nil {
			t.Errorf("%d wait, %v; want 1", n, err)
		}
		if got := h.told(); len(got) != 0 {
			t.Errorf("history %q, want nothing yet", got)
		}
	}
	settled := func(t *testing.T, h *home) {
		t.Helper()
		if n, err := h.disk.Settle(t.Context()); n != 0 || err != nil {
			t.Errorf("%d wait, %v; want none", n, err)
		}
		h.wantFiles("a.fr.srt=one")
		h.wantRecord("one")
	}
	t.Run("the media folder is not mounted", func(t *testing.T) {
		h := newHome(t)
		p := h.saving("one")
		h.must(os.Rename(h.media, h.media+".away"))
		h.must(os.Mkdir(h.media, 0o755))
		wait(t, h, p)
		h.must(os.Remove(h.media))
		h.must(os.Rename(h.media+".away", h.media))
		settled(t, h)
	})
	t.Run("a second disk below it is not", func(t *testing.T) {
		h := newHome(t)
		h.must(os.MkdirAll(filepath.Join(h.media, "Other"), 0o755))
		p := h.saving("one")
		h.must(os.Rename(h.folder, h.media+".away"))
		h.must(os.Remove(filepath.Join(h.media, "Other")))
		wait(t, h, p)
		h.must(os.Rename(h.media+".away", h.folder))
		settled(t, h)
	})
	t.Run("the folder takes no file", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root may write everywhere")
		}
		h := newHome(t)
		p := h.saving("one")
		h.must(os.Chmod(h.folder, 0o555))
		if h.disk.CanWrite(h.video) == nil {
			t.Error("CanWrite says yes")
		}
		wait(t, h, p)
		h.must(os.Chmod(h.folder, 0o755))
		settled(t, h)
	})
	t.Run("a folder that is really gone is not waited for", func(t *testing.T) {
		h := newHome(t)
		h.must(os.MkdirAll(filepath.Join(h.media, "Other"), 0o755))
		p := h.saving("one")
		h.must(os.RemoveAll(h.folder))
		if err := h.do(p); !errors.Is(err, ErrVideoGone) {
			t.Errorf("%v, want ErrVideoGone", err)
		}
		h.wantNoPlans()
	})
}

func TestNothingOutsideTheMediaFolders(t *testing.T) {
	h := newHome(t)
	outside := t.TempDir()
	h.must(os.WriteFile(filepath.Join(outside, "x.mkv"), []byte("v"), 0o644))
	if _, _, err := h.disk.Open(filepath.Join(outside, "x.mkv")); !errors.Is(err, ErrAway) {
		t.Errorf("%v, want ErrAway", err)
	}
	h.must(os.Symlink(outside, filepath.Join(h.media, "Link")))
	if _, _, err := h.disk.Open(filepath.Join(h.media, "Link", "x.mkv")); err == nil {
		t.Error("a link led out of the media folder")
	}
	p := h.saving("one")
	p.Path = filepath.Join(h.media, "x.srt")
	if err := h.do(p); !errors.Is(err, ErrChanged) {
		t.Errorf("%v, want ErrChanged for a file that is not beside the video", err)
	}
}

func TestNoErrorNamesAPath(t *testing.T) {
	h := newHome(t)
	h.must(os.Rename(h.media, h.media+".away"))
	_, _, err := h.disk.Open(h.video)
	if err == nil || strings.Contains(err.Error(), "tv") || strings.Contains(err.Error(), "Show") {
		t.Errorf("%v, want an error without the path", err)
	}
}

func TestReadGivesWhatALaterChangeNames(t *testing.T) {
	h := newHome(t)
	h.must(h.do(h.saving("one")))
	text, sum, err := h.disk.Read(h.ours)
	if err != nil || string(text) != "one" || sum != Sum([]byte("one")) {
		t.Errorf("%q %s %v", text, sum, err)
	}
	if _, _, err := h.disk.Read(filepath.Join(h.folder, "none.srt")); !errors.Is(err, ErrChanged) {
		t.Errorf("%v, want ErrChanged", err)
	}
}

func TestASaveTakesNoNameThatIsTaken(t *testing.T) {
	h := newHome(t)
	h.write("a.fr.srt", "un") // the same words, from somebody else
	if err := h.do(h.saving("un")); !errors.Is(err, ErrTaken) {
		t.Errorf("%v, want ErrTaken", err)
	}
	h.wantRecord("")
	h.wantNoPlans()
	if got := h.told(); len(got) != 0 {
		t.Errorf("history %q for a save that did not begin", got)
	}
}

func TestAPlanThatCannotBeRepeatedIsRefused(t *testing.T) {
	h := newHome(t)
	for name, spoil := range map[string]func(*store.Plan){
		"no record":    func(p *store.Plan) { p.After = nil },
		"another text": func(p *store.Plan) { p.Text = []byte("other") },
		"too large":    func(p *store.Plan) { p.Text = make([]byte, MaxText+1) },
		"no job":       func(p *store.Plan) { p.Job = "" },
	} {
		p := h.saving("un")
		spoil(p)
		if err := h.do(p); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	h.wantFiles()
	h.wantNoPlans()
}

// An update empties the list of titles: a save that waits must outlive that.
func TestASaveWaitsUntilASourceListsItsVideoAgain(t *testing.T) {
	h := newHome(t)
	if at, _ := h.kill(1, func() { _ = h.do(h.saving("un")) }); at != "begun" {
		t.Fatalf("killed at %q", at)
	}
	h.must(h.store.KeepSources(t.Context()))
	if n, err := h.disk.Settle(t.Context()); n != 1 || err != nil {
		t.Errorf("%d wait, %v; want one", n, err)
	}
	h.wantFiles()
	h.read(1)
	if n, err := h.disk.Settle(t.Context()); n != 0 || err != nil {
		t.Errorf("%d wait, %v; want none", n, err)
	}
	h.wantFiles("a.fr.srt=un")
	h.wantRecord("un")
}
