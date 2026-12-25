package library

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
	"go.yaml.in/yaml/v4"
)

// house is a media folder, an invented Radarr that sees it as /movies, and the
// library over both.
type house struct {
	*testing.T
	radarr *invented.Radarr
	lib    *Library
	store  *store.Store
	media  string
	inside []ffmpeg.Stream // what every video holds
	broken error           // of the look into a video
	looks  int
}

func newHouse(t *testing.T, films ...invented.Film) *house {
	t.Helper()
	h := &house{T: t, radarr: invented.NewRadarr(films...), media: filepath.Join(t.TempDir(), "films")}
	h.inside = []ffmpeg.Stream{{Type: "video", FrameRate: 24}, {Type: "audio", Language: "eng", Index: 1}}
	for i := range films {
		if films[i].File != "" {
			h.write(strings.TrimPrefix(films[i].File, "/movies/"), "a video")
		}
	}
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "subflux.db"), bolttable.Options{})
	h.must(err)
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	h.store = st
	quiet := slog.New(slog.DiscardHandler)
	h.lib = New(st, disk.New(st, func() []string { return []string{h.media} }, quiet), func(context.Context, *os.File) ([]ffmpeg.Stream, error) {
		h.looks++
		return h.inside, h.broken
	}, quiet)
	server := httptest.NewServer(h.radarr)
	t.Cleanup(server.Close)
	c, err := radarr.New(server.URL, masked.NewSecret(invented.Key), server.Client(), httpclient.WithBaseDelay(time.Millisecond))
	h.must(err)
	h.lib.Set([]Source{{Name: "films", Reader: Radarr(c, []string{"no-subflux"}), Paths: []Mapping{{From: "/movies", To: h.media}}}},
		Rules{Languages: policy(t, "default: [{tag: fr}, {tag: en}]"), Ignored: []string{"pgs"}})
	return h
}

func policy(t *testing.T, text string) language.Policy {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(text), &n); err != nil {
		t.Fatal(err)
	}
	p, bad := language.ParsePolicy(n.Content[0])
	if len(bad) != 0 {
		t.Fatal(bad)
	}
	return p
}

func (h *house) must(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

func (h *house) write(name, text string) {
	h.Helper()
	path := filepath.Join(h.media, name)
	h.must(os.MkdirAll(filepath.Dir(path), 0o755))
	h.must(os.WriteFile(path, []byte(text), 0o644))
}

// read reads everything: the source, the folders and the videos.
func (h *house) read() Read {
	h.Helper()
	got, err := h.lib.ReadAll(h.Context(), "films", false)
	h.must(err)
	h.look(got)
	return got
}

func (h *house) look(r Read) {
	h.Helper()
	_, err := h.lib.Look(h.Context(), r.Folders...)
	h.must(err)
	h.each(func(v *Video) {
		if v.State == NotRead {
			_ = h.lib.ReadTracks(h.Context(), v.Path)
		}
	})
}

func (h *house) each(do func(*Video)) {
	h.Helper()
	titles, err := h.store.Titles(h.Context(), "")
	h.must(err)
	locks, err := h.lib.Locks(h.Context())
	h.must(err)
	for i := range titles {
		videos, err := h.lib.Videos(h.Context(), &titles[i], locks)
		h.must(err)
		for j := range videos {
			do(&videos[j])
		}
	}
}

// want compares every video, each as "name state: fr missing, en there".
func (h *house) want(want ...string) {
	h.Helper()
	var got []string
	h.each(func(v *Video) {
		line := filepath.Base(v.Path)
		if v.State != Ready {
			line += " " + string(v.State)
		}
		for i, w := range v.Wants {
			line += map[bool]string{true: ": ", false: ", "}[i == 0] + w.Lang
			if w.Kind != "" {
				line += "/" + w.Kind
			}
			line += " " + string(w.Have)
			if w.Locked {
				line += " locked"
			}
		}
		got = append(got, line)
	})
	slices.Sort(got)
	if !slices.Equal(got, want) {
		h.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func made(id int, name string) invented.Film {
	folder := "/movies/" + name
	return invented.Film{ID: id, TMDB: 600 + id, Title: name, Language: "English", Year: 1999, Folder: folder, File: folder + "/" + name + ".mkv", Size: 7, Release: name + ".1999.1080p-GRP"}
}

func TestAFilmFromRadarr(t *testing.T) {
	f := made(1, "One")
	f.Language, f.IMDb, f.Others, f.Tags = "Spanish (Latino)", "tt0000001", []string{"Uno", "one", "Uno", ""}, []int{4}
	h := newHouse(t, f, invented.Film{ID: 2, Title: "Not out yet", Folder: "/movies/Not out yet"})
	h.radarr.Tag(4, "No-Subflux")
	h.read()
	titles, err := h.store.Titles(t.Context(), "films")
	h.must(err)
	got := titles[0]
	video := filepath.Join(h.media, "One", "One.mkv")
	if got.ID != "movie-tmdb-601" || got.Original != "es-419" || got.IMDb != "tt0000001" || !got.LeftOut || got.Year != 1999 ||
		!slices.Equal(got.Names, []string{"Uno"}) || got.Files["1001"].Path != video || got.Files["1001"].Release != "One.1999.1080p-GRP" || got.Folder != filepath.Join(h.media, "One") {
		t.Errorf("%+v", got)
	}
	if of := got.At(video); len(of) != 1 || of[0].Title != got.ID {
		t.Errorf("it holds %+v", of)
	}
	if got := titles[1]; got.ID != "" || len(got.Files) != 0 || len(got.Episodes) != 1 {
		t.Errorf("without number and file: %+v", got)
	}
}

func TestWhatIsMissing(t *testing.T) {
	h := newHouse(t, made(1, "One"), made(2, "Two"), made(3, "Three"))
	h.inside = append(h.inside, ffmpeg.Stream{Type: "subtitle", Codec: "hdmv_pgs_subtitle", Language: "fre"})
	h.write("One/One.fr.srt", "un")
	h.write("Two/Two.en.sdh.srt", "for the deaf")
	h.write("Two/Two.fr-CA.srt", "of Canada")
	h.read()
	h.want("One.mkv: fr there, en missing", "Three.mkv: fr missing, en missing", "Two.mkv: fr there, en missing")
}

func TestATrackInTheVideoCounts(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	h.inside = append(h.inside, ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Language: "eng"},
		ffmpeg.Stream{Type: "subtitle", Codec: "subrip", Language: "fre", Forced: true})
	h.lib.rules.Languages = policy(t, "default: [{tag: fr, variants: [standard, forced]}, {tag: en}]")
	h.read()
	h.want("One.mkv: fr missing, fr/forced there, en there")
	h.read()
	if h.looks != 1 {
		t.Errorf("%d looks into one video", h.looks)
	}
	h.write("One/One.mkv", "another video") // Radarr did not do it
	folders, err := h.lib.Folders(t.Context())
	h.must(err)
	h.look(Read{Folders: folders})
	if h.looks != 2 {
		t.Errorf("%d looks after it changed", h.looks)
	}
}

func TestTheLanguagesFollowTheSound(t *testing.T) {
	french := made(1, "One")
	french.Language = "French"
	h := newHouse(t, french, made(2, "Two"))
	h.lib.rules.Languages = policy(t, "default: [{tag: fr}]\nrules: [{audio: fr, targets: [{tag: de}]}]")
	h.read()
	h.want("One.mkv: de missing", "Two.mkv: fr missing")
}

func TestNothingIsMissingFromWhatNobodySaw(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	r, err := h.lib.ReadAll(t.Context(), "films", false)
	h.must(err)
	h.want("One.mkv not_looked: fr unknown, en unknown")

	h.broken = errors.New("no")
	h.write("One/One.en.srt", "one")
	h.look(r)
	h.want("One.mkv tracks_unknown: fr unknown, en there")
	h.broken = nil
	h.look(r)
	h.want("One.mkv: fr missing, en there")

	h.must(os.Rename(h.media, h.media+".away"))
	h.must(os.Mkdir(h.media, 0o755))
	if away, err := h.lib.Look(t.Context(), r.Folders...); away != 1 || err != nil {
		t.Errorf("%d away, %v", away, err)
	}
	h.want("One.mkv away: fr unknown, en unknown")
	h.must(os.Remove(h.media))
	h.must(os.Rename(h.media+".away", h.media))

	h.must(os.Rename(filepath.Join(h.media, "One", "One.mkv"), filepath.Join(h.media, "One", "Other.mkv")))
	h.look(r)
	h.want("One.mkv gone: fr unknown, en unknown")
	h.write("One/One.mkv", "a video")
	h.write("One/One.mp4", "a second")
	h.look(r)
	h.want("One.mkv shared: fr unknown, en there")
}

func TestALockHoldsForTheTitle(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	h.read()
	l := store.Lock{At: time.Now(), Lang: "fr", Title: store.MovieID(601)}
	h.must(h.store.SetLocks(t.Context(), l))
	h.want("One.mkv: fr missing locked, en missing")
}

func TestAChangeIsNoticed(t *testing.T) {
	h := newHouse(t, made(1, "One"), made(2, "Two"))
	now := time.Now().Truncate(time.Second)
	h.read()

	next := func(want int) Read {
		t.Helper()
		r, err := h.lib.ReadChanges(t.Context(), "films")
		h.must(err)
		if r.Written != want {
			t.Errorf("%d titles changed, want %d", r.Written, want)
		}
		h.look(r)
		return r
	}
	next(0)
	three := made(3, "Three")
	h.write("Three/Three.mkv", "a video")
	h.radarr.Put(&three, now)
	next(1)
	h.want("One.mkv: fr missing, en missing", "Three.mkv: fr missing, en missing", "Two.mkv: fr missing, en missing")

	h.radarr.Asked()
	next(0)
	if got := h.radarr.Asked(); slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, "/api/v3/movie") }) {
		t.Errorf("nothing changed and it asked %q", got)
	}

	// One second later, though it was written down late: the time is asked again.
	h.must(os.Rename(filepath.Join(h.media, "Two"), filepath.Join(h.media, "Two (1999)")))
	two := made(2, "Two")
	two.Folder, two.File = "/movies/Two (1999)", "/movies/Two (1999)/Two.mkv"
	h.radarr.Put(&two, now.Add(-time.Second))
	if r := next(1); !slices.Equal(r.Folders, []string{filepath.Join(h.media, "Two"), filepath.Join(h.media, "Two (1999)")}) {
		t.Errorf("folders %q, want the old one first", r.Folders)
	}

	// Without a mark all is read.
	h.must(h.store.DB().Update(t.Context(), func(*bolttable.Tx) error { return nil }))
	h.radarr.Drop(1)
	next(0) // the history does not tell it
	if r := h.read(); r.Gone != 1 {
		t.Errorf("%+v, want one gone", r)
	}
}

func TestAFilmThatMovedKeepsItsSubtitle(t *testing.T) {
	h := newHouse(t, made(1, "One"), made(2, "Two"))
	h.read()
	video := filepath.Join(h.media, "One", "One.mkv")
	f, v, err := h.lib.disk.Open(video)
	h.must(err)
	h.must(f.Close())
	p := &store.Plan{Job: store.Save, Video: video, For: []store.Of{{Title: store.MovieID(601)}}, Text: []byte("un"), At: time.Now()}
	p.Path = filepath.Join(h.media, "One", "One.fr.srt")
	p.SHA256 = disk.Sum(p.Text)
	p.After = &store.Subtitle{Path: p.Path, Video: video, SHA256: p.SHA256, Size: 2, Version: v}
	p.After.Lang = "fr"
	h.must(h.lib.disk.Do(t.Context(), p))

	h.must(os.Rename(filepath.Join(h.media, "One"), filepath.Join(h.media, "Uno")))
	moved := made(1, "One")
	moved.Folder, moved.File = "/movies/Uno", "/movies/Uno/One.mkv"
	h.radarr.Put(&moved, time.Now())
	r, err := h.lib.ReadChanges(t.Context(), "films")
	h.must(err)
	h.look(r)
	h.want("One.mkv: fr there, en missing", "Two.mkv: fr missing, en missing")
	h.each(func(v *Video) {
		if v.Path == filepath.Join(h.media, "Uno", "One.mkv") && v.Files[0].Ours == nil {
			t.Error("our subtitle was not known again")
		}
	})
}

func TestASourceThatRestartsMeanwhile(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	h.lib.sources["films"].Reader = restarting{h.lib.sources["films"].Reader, h.radarr}
	if _, err := h.lib.ReadAll(t.Context(), "films", false); !errors.Is(err, ErrRestarted) {
		t.Errorf("%v, want ErrRestarted", err)
	}
	h.want()
}

type restarting struct {
	Reader
	radarr *invented.Radarr
}

func (r restarting) All(ctx context.Context) ([]store.Title, error) {
	defer r.radarr.Restart()
	return r.Reader.All(ctx)
}

func TestAnEmptiedSource(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	h.read()
	h.radarr.Drop(1)
	if _, err := h.lib.ReadAll(t.Context(), "films", false); !errors.Is(err, store.ErrEmptied) {
		t.Errorf("%v, want ErrEmptied", err)
	}
	r, err := h.lib.ReadAll(t.Context(), "films", true)
	if err != nil || r.Gone != 1 {
		t.Errorf("%+v, %v", r, err)
	}
}

func TestPaths(t *testing.T) {
	s := &source{Paths: []Mapping{{"/movies", "/media/films"}, {"/movies/4k/", "/media/uhd"}, {"/data", "/"}}}
	for from, want := range map[string]string{
		"/movies/A/a.mkv": "/media/films/A/a.mkv", "/movies/4k/A/a.mkv": "/media/uhd/A/a.mkv", "/movies2/a.mkv": "/movies2/a.mkv",
		"/data/a.mkv": "/a.mkv", "/movies": "/media/films", "/movies/../etc/a.mkv": "/movies/../etc/a.mkv",
	} {
		if got := s.here(from); got != want {
			t.Errorf("%s is %s, want %s", from, got, want)
		}
	}
	titles := []store.Title{{Folder: "/movies/A", Episodes: []store.Listed{{File: "1"}, {File: "2"}}, Files: map[string]store.File{
		"1": {Path: "/movies/A/a\nb.mkv"}, "2": {Path: "/movies/A/ok.mkv"}, "3": {Path: "/movies/../etc/a.mkv"},
	}}}
	if n := s.place(titles); n != 2 || len(titles[0].Files) != 1 || titles[0].Episodes[0].File != "" || titles[0].Episodes[1].File != "2" {
		t.Errorf("%d refused, %+v", n, titles)
	}
}

func TestFoldersThatAreNotOurs(t *testing.T) {
	h := newHouse(t, made(1, "One"), made(2, "Two"))
	misplaced := func(want ...string) {
		t.Helper()
		got, err := h.lib.Misplaced(t.Context(), "films")
		h.must(err)
		if !slices.Equal(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	h.read()
	misplaced()
	h.must(os.RemoveAll(filepath.Join(h.media, "Two")))
	h.read()
	h.lookAll()
	misplaced() // one film that is gone is no wrong folder
	h.write("Else/x", "x")
	h.must(os.RemoveAll(filepath.Join(h.media, "One")))
	h.lookAll()
	misplaced(h.media) // but all of them are
	h.lib.sources["films"].Paths = nil
	h.read()
	h.lookAll()
	misplaced("/movies")
}

func (h *house) lookAll() {
	h.Helper()
	folders, err := h.lib.Folders(h.Context())
	h.must(err)
	h.look(Read{Folders: folders})
}

func TestAFilmInWhichNobodySpeaks(t *testing.T) {
	h := newHouse(t, made(1, "One"))
	h.inside = []ffmpeg.Stream{{Type: "audio", Codec: "aac", Language: "zxx"}}
	h.read()
	h.want("One.mkv")
	h = newHouse(t, made(1, "One"))
	h.inside = []ffmpeg.Stream{{Type: "audio", Codec: "aac", Language: "zxx"}, {Type: "audio", Codec: "aac", Language: "eng"}}
	h.read()
	h.want("One.mkv: fr missing, en missing")
}
