package mediawrite_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

func names(inv mediawrite.Inventory) []string {
	var out []string
	for _, f := range inv.Files {
		out = append(out, f.Name)
	}
	return out
}

func TestSearchListReadsNoUnmanagedBytes(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	langs := []string{"en", "fr", "de", "es", "it", "pt", "nl", "sv", "da", "fi"}
	videos := make([]string, 0, 500)
	for i := range 500 {
		v := filepath.Join(b, "Show", fmt.Sprintf("E%03d", i+1), fmt.Sprintf("E%03d.mkv", i+1))
		writeFile(t, v, "video")
		for _, l := range langs {
			writeFile(t, filepath.Join(filepath.Dir(v), fmt.Sprintf("E%03d.%s.srt", i+1, l)), srtOf(l))
		}
		videos = append(videos, v)
	}
	store := openStore(t)
	insts := seed(t, store, videos...)
	var reads atomic.Int32
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, func(f *mediawrite.Faults) {
		openRead := f.OpenRead
		f.OpenRead = func(dir *os.Root, name string) (*os.File, fs.FileInfo, error) {
			reads.Add(1)
			return openRead(dir, name)
		}
	})
	run(t, w)

	for pass := range 2 {
		for _, inst := range insts {
			inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{})
			if err != nil {
				t.Fatalf("pass %d: List(%d): %v", pass, inst, err)
			}
			if len(inv.Files) != len(langs) {
				t.Fatalf("pass %d: List(%d) found %d files, want %d", pass, inst, len(inv.Files), len(langs))
			}
			for _, f := range inv.Files {
				if f.Managed || f.Expect != (mediawrite.Expectation{}) {
					t.Errorf("pass %d: %s: managed %v, expectation %v; want an unmanaged file with the zero expectation", pass, f.Name, f.Managed, f.Expect)
				}
			}
		}
	}
	if got := reads.Load(); got != 0 {
		t.Errorf("search passes opened %d unmanaged files, want none", got)
	}

	for pass := range 2 {
		inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{UnmanagedExpect: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range inv.Files {
			want := mediawrite.Expectation{SHA256: sha256.Sum256([]byte(srtOf(strings.Split(f.Name, ".")[1])))}
			if f.Expect != want {
				t.Errorf("view pass %d: %s expectation %x, want generation 0 and its content hash", pass, f.Name, f.Expect.SHA256)
			}
		}
	}
	if got := reads.Load(); got != int32(len(langs)) {
		t.Errorf("two view passes opened %d files, want %d: one hash each, then the cache", got, len(langs))
	}

	inv, err := w.List(t.Context(), insts[1], mediawrite.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := inv.Files[0]
	if _, err := w.Retime(t.Context(), f.File, f.Expect, timing.Shift{Ms: 1000}, nil); !errors.Is(err, mediawrite.ErrExpectation) {
		t.Errorf("Retime with a search pass's zero expectation = %v, want ErrExpectation", err)
	}
	if err := w.Delete(t.Context(), f.File, f.Expect); !errors.Is(err, mediawrite.ErrExpectation) {
		t.Errorf("Delete with a search pass's zero expectation = %v, want ErrExpectation", err)
	}
	if _, err := w.Current(t.Context(), f.File, f.Expect); !errors.Is(err, mediawrite.ErrExpectation) {
		t.Errorf("Current with a search pass's zero expectation = %v, want ErrExpectation", err)
	}
	if got := reads.Load(); got != int32(len(langs)) {
		t.Errorf("a zero expectation read %d unmanaged files", got-int32(len(langs)))
	}
}

func TestListSeasonFolder(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	season, movie := filepath.Join(b, "Show", "Season 1"), filepath.Join(b, "Movie")
	files := []string{
		"Show S01E01.mkv", "Show S01E01.en.srt", "Show S01E01.fr.forced.2.srt",
		"Show S01E02.mkv", "Show S01E02.en.srt", "Show S01E02.pt-BR.sdh.ass",
		"Show S01E03.mkv",
	}
	for _, f := range files {
		writeFile(t, filepath.Join(season, f), srtOf(f))
	}
	for _, f := range []string{"Movie.mkv", "Movie.mp4", "Movie.en.srt", "Movie.Extended.mkv", "Movie.Extended.en.srt"} {
		writeFile(t, filepath.Join(movie, f), srtOf(f))
	}
	store := openStore(t)
	insts := seed(t, store,
		filepath.Join(season, "Show S01E01.mkv"), filepath.Join(season, "Show S01E02.mkv"), filepath.Join(season, "Show S01E03.mkv"),
		filepath.Join(movie, "Movie.mkv"), filepath.Join(movie, "Movie.mp4"), filepath.Join(movie, "Movie.Extended.mkv"),
	)
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)
	list := func(i int) mediawrite.Inventory {
		inv, err := w.List(t.Context(), insts[i], mediawrite.ListOptions{})
		if err != nil {
			t.Fatalf("List(%d): %v", i, err)
		}
		return inv
	}

	e1 := list(0)
	if got, want := names(e1), []string{"Show S01E01.en.srt", "Show S01E01.fr.forced.2.srt"}; !slices.Equal(got, want) {
		t.Errorf("episode 1 lists %q, want %q", got, want)
	}
	if len(e1.Files) == 2 {
		f := e1.Files[1]
		if f.Tag != mustTag("fr") || f.Flags != (language.Flags{Forced: true}) || f.Ordinal != 2 || f.File.Inst() != insts[0] {
			t.Errorf("%s read as %v %+v ordinal %d of instance %d", f.Name, f.Tag, f.Flags, f.Ordinal, f.File.Inst())
		}
	}
	if got, want := names(list(1)), []string{"Show S01E02.en.srt", "Show S01E02.pt-BR.sdh.ass"}; !slices.Equal(got, want) {
		t.Errorf("episode 2 lists %q, want %q", got, want)
	}
	if e3 := list(2); len(e3.Files) != 0 || len(e3.Unparsed) != 0 {
		t.Errorf("episode 3 lists %q and %q, want nothing", names(e3), e3.Unparsed)
	}
	if got := names(list(5)); !slices.Equal(got, []string{"Movie.Extended.en.srt"}) {
		t.Errorf("Movie.Extended.mkv lists %q, want its own subtitle", got)
	}
	for _, i := range []int{3, 4} {
		inv := list(i)
		if len(inv.Files) != 0 || !slices.Equal(inv.Unparsed, []string{"Movie.en.srt"}) {
			t.Errorf("video %d sharing the stem Movie lists %q, unparsed %q; want only Movie.en.srt unparsed", i, names(inv), inv.Unparsed)
		}
	}
}

// TestListAccentApart: a subtitle belongs to its video however the two names
// spell an accent, as one sign with its letter or, as macOS does, as two.
func TestListAccentApart(t *testing.T) {
	t.Parallel()
	const one, two = "Am\u00e9lie", "Ame\u0301lie"
	b := filepath.Join(t.TempDir(), "b")
	files := []string{one + ".mkv", two + ".fr.srt", one + ".en.srt", two + " 2.mkv", one + " 2.fr.srt"}
	for _, f := range files {
		writeFile(t, filepath.Join(b, "Films", f), srtOf(f))
	}
	store := openStore(t)
	insts := seed(t, store, filepath.Join(b, "Films", one+".mkv"), filepath.Join(b, "Films", two+" 2.mkv"))
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)
	for i, want := range [][]string{{two + ".fr.srt", one + ".en.srt"}, {one + " 2.fr.srt"}} {
		inv, err := w.List(t.Context(), insts[i], mediawrite.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		got := names(inv)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || len(inv.Unparsed) != 0 {
			t.Errorf("video %d lists %+q, unparsed %+q; want %+q", i, got, inv.Unparsed, want)
		}
	}
	t.Run("two videos whose names only spell it apart", func(t *testing.T) {
		b := filepath.Join(t.TempDir(), "b")
		for _, f := range []string{one + ".mkv", two + ".mkv", one + ".en.srt", two + ".en.srt"} {
			writeFile(t, filepath.Join(b, "Films", f), srtOf(f))
		}
		store := openStore(t)
		insts := seed(t, store, filepath.Join(b, "Films", one+".mkv"), filepath.Join(b, "Films", two+".mkv"))
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
		run(t, w)
		for i, want := range []string{one + ".en.srt", two + ".en.srt"} {
			inv, err := w.List(t.Context(), insts[i], mediawrite.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := names(inv); !slices.Equal(got, []string{want}) || len(inv.Unparsed) != 0 {
				t.Errorf("video %d lists %+q, unparsed %+q; want %+q", i, got, inv.Unparsed, want)
			}
		}
	})
	t.Run("two videos of one name share a subtitle that spells it apart", func(t *testing.T) {
		b := filepath.Join(t.TempDir(), "b")
		for _, f := range []string{one + ".mkv", one + ".mp4", two + ".en.srt"} {
			writeFile(t, filepath.Join(b, "Films", f), srtOf(f))
		}
		store := openStore(t)
		insts := seed(t, store, filepath.Join(b, "Films", one+".mkv"), filepath.Join(b, "Films", one+".mp4"))
		w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
		run(t, w)
		for i := range insts {
			inv, err := w.List(t.Context(), insts[i], mediawrite.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(inv.Files) != 0 || !slices.Equal(inv.Unparsed, []string{two + ".en.srt"}) {
				t.Errorf("video %d lists %+q, unparsed %+q; want only %+q unparsed", i, names(inv), inv.Unparsed, two+".en.srt")
			}
		}
	})
}

func TestReconcileChangedFile(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	videos := []string{filepath.Join(dir, "E01.mkv"), filepath.Join(dir, "E02.mkv"), filepath.Join(dir, "E03.mkv"), filepath.Join(dir, "E04.mkv")}
	for _, v := range videos {
		writeFile(t, v, "video")
	}
	store := openStore(t)
	insts, keys := seedKeys(t, store, videos...)
	edited := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
	sameSize := landRecord(t, store, insts[3], keys[3], filepath.Join(dir, "E04.en.srt"), srtOf("ours"))
	writeFile(t, filepath.Join(dir, sameSize.Name), srtOf("OURS"))
	gone := landRecord(t, store, insts[1], keys[1], filepath.Join(dir, "E02.en.srt"), srtOf("ours"))
	touched := landRecord(t, store, insts[2], keys[2], filepath.Join(dir, "E03.en.srt"), srtOf("ours"))
	writeFile(t, filepath.Join(dir, edited.Name), srtOf("the user's"))
	if err := os.Remove(filepath.Join(dir, gone.Name)); err != nil {
		t.Fatal(err)
	}
	later := time.Unix(0, touched.Identity.MtimeNs).Add(time.Hour)
	for _, name := range []string{touched.Name, sameSize.Name} {
		if err := os.Chtimes(filepath.Join(dir, name), later, later); err != nil {
			t.Fatal(err)
		}
	}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)

	inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Files) != 1 || inv.Files[0].Managed || inv.Files[0].Expect != (mediawrite.Expectation{SHA256: sha256.Sum256([]byte(srtOf("the user's")))}) {
		t.Errorf("the edited file lists as %+v, want the user's unmanaged file", inv.Files)
	}
	if got := recordNames(t, store, insts[0]); len(got) != 0 {
		t.Errorf("the edited file kept its record: %q", got)
	}
	if _, found, err := store.Baseline(t.Context(), insts[0], edited.Name); err != nil || found {
		t.Errorf("the edited file kept its baseline (%v, %v)", found, err)
	}

	if inv, err := w.List(t.Context(), insts[1], mediawrite.ListOptions{}); err != nil || len(inv.Files) != 0 {
		t.Errorf("the removed file: List = %q, %v; want nothing", names(inv), err)
	}
	if got := recordNames(t, store, insts[1]); len(got) != 0 {
		t.Errorf("the removed file kept its record: %q", got)
	}

	inv, err = w.List(t.Context(), insts[2], mediawrite.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := mediawrite.Expectation{Generation: touched.Generation, SHA256: touched.Identity.SHA256}
	if len(inv.Files) != 1 || !inv.Files[0].Managed || inv.Files[0].Expect != want {
		t.Errorf("a file with only its mtime moved lists as %+v, want managed at %+v", inv.Files, want)
	}

	inv, err = w.List(t.Context(), insts[3], mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Files) != 1 || inv.Files[0].Managed || inv.Files[0].Expect != (mediawrite.Expectation{SHA256: sha256.Sum256([]byte(srtOf("OURS")))}) {
		t.Errorf("a same-size edit lists as %+v, want the user's unmanaged file", inv.Files)
	}
	if got := recordNames(t, store, insts[3]); len(got) != 0 {
		t.Errorf("the same-size edit kept its record: %q", got)
	}
}

func TestListKeepsRecordOnReadError(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	video := filepath.Join(dir, "S01E01.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	insts, keys := seedKeys(t, store, video)
	rec := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "S01E01.en.srt"), srtOf("ours"))
	writeFile(t, filepath.Join(dir, "S01E01.fr.srt"), srtOf("the user's"))
	later := time.Unix(0, rec.Identity.MtimeNs).Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, rec.Name), later, later); err != nil {
		t.Fatal(err)
	}
	logs := &logRecords{}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b), Logger: slog.New(logs)}, func(f *mediawrite.Faults) {
		f.OpenRead = func(_ *os.Root, name string) (*os.File, fs.FileInfo, error) {
			return nil, nil, &fs.PathError{Op: "openat", Path: name, Err: syscall.EIO}
		}
	})
	run(t, w)

	inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]mediawrite.Expectation{
		rec.Name:        {Generation: rec.Generation, SHA256: rec.Identity.SHA256},
		"S01E01.fr.srt": {},
	}
	if len(inv.Files) != len(want) {
		t.Fatalf("List = %q, want %d files", names(inv), len(want))
	}
	for _, f := range inv.Files {
		if e, ok := want[f.Name]; !ok || f.Expect != e || f.Managed != (f.Name == rec.Name) {
			t.Errorf("%s lists managed=%v at %+v, want the expectation %+v", f.Name, f.Managed, f.Expect, e)
		}
	}
	if got := recordNames(t, store, insts[0]); !slices.Equal(got, []string{rec.Name}) {
		t.Errorf("records = %q after a failed read, want %q kept", got, rec.Name)
	}
	if _, found, err := store.Baseline(t.Context(), insts[0], rec.Name); err != nil || !found {
		t.Errorf("the baseline after a failed read: found %v (%v), want it kept", found, err)
	}
	rows, err := store.Coverage(t.Context(), keys[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Coverage != statedb.Exact || !rows[0].Locked {
		t.Errorf("coverage = %+v, want the pair still Exact and locked", rows)
	}
	if infos := logs.messages(slog.LevelInfo); len(infos) != 0 {
		t.Errorf("INFO logs %q, want no record dropped", infos)
	}
	if warns := logs.messages(slog.LevelWarn); len(warns) != 2 {
		t.Errorf("WARN logs %q, want one per file that could not be read", warns)
	}
	if text := logs.text(); strings.Count(text, fmt.Sprintf("instance=%d", insts[0])) != 2 || strings.Contains(text, " name=") || strings.Contains(text, " dir=") {
		t.Errorf("logs %q, want both unread files named by instance %d alone", text, insts[0])
	}
}

func TestListOmitsFileGoneAtRead(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	video := filepath.Join(dir, "S01E01.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	insts, keys := seedKeys(t, store, video)
	rec := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "S01E01.en.srt"), srtOf("ours"))
	writeFile(t, filepath.Join(dir, "S01E01.fr.srt"), srtOf("the user's"))
	later := time.Unix(0, rec.Identity.MtimeNs).Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, rec.Name), later, later); err != nil {
		t.Fatal(err)
	}
	// Each file is removed between the directory read and its hash.
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, func(f *mediawrite.Faults) {
		f.OpenRead = func(_ *os.Root, name string) (*os.File, fs.FileInfo, error) {
			return nil, nil, &fs.PathError{Op: "openat", Path: name, Err: syscall.ENOENT}
		}
	})
	run(t, w)

	inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(inv); !slices.Equal(got, []string{"S01E01.fr.srt"}) {
		t.Errorf("List = %q, want the managed file gone at its read left out and the unread unmanaged one listed", got)
	}
	if got := recordNames(t, store, insts[0]); len(got) != 0 {
		t.Errorf("records = %q, want the gone file's dropped", got)
	}
	inv, err = w.List(t.Context(), insts[0], mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Files) != 0 {
		t.Errorf("List with expectations = %+v, want no file gone at its read", inv.Files)
	}
}

func TestReconcileSkipsPendingIntent(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	video := filepath.Join(dir, "E01.mkv")
	writeFile(t, video, "video")
	store := openStore(t)
	insts, keys := seedKeys(t, store, video)
	rec := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)
	// Begun after the boot recovery, the intent waits for the next probe's.
	if err := store.BeginDelete(t.Context(), video, insts[0], rec.Name, rec.Identity.SHA256); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, rec.Name)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "E01.fr.srt"), srtOf("fr"))

	inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{})
	if err != nil {
		t.Fatalf("List beside a pending intent: %v", err)
	}
	if got := names(inv); !slices.Equal(got, []string{"E01.fr.srt"}) {
		t.Errorf("List = %q, want the pending name skipped", got)
	}
	if got := recordNames(t, store, insts[0]); !slices.Equal(got, []string{rec.Name}) {
		t.Errorf("records = %q, want the pending name's kept for recovery", got)
	}
}

func TestUnreadableDirChangesNothing(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	missing, unreadable, videoless := filepath.Join(b, "Missing"), filepath.Join(b, "Unreadable"), filepath.Join(b, "Videoless")
	videos := []string{filepath.Join(missing, "E01.mkv"), filepath.Join(unreadable, "E02.mkv"), filepath.Join(videoless, "E03.mkv")}
	for _, v := range videos {
		writeFile(t, v, "video")
	}
	store := openStore(t)
	insts, keys := seedKeys(t, store, videos...)
	for i, v := range videos {
		landRecord(t, store, insts[i], keys[i], filepath.Join(filepath.Dir(v), fmt.Sprintf("E%02d.en.srt", i+1)), srtOf("ours"))
	}
	if err := os.RemoveAll(missing); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(videos[2]); err != nil {
		t.Fatal(err)
	}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, func(f *mediawrite.Faults) {
		readDir := f.ReadDir
		f.ReadDir = func(dir *os.Root) ([]fs.DirEntry, error) {
			if filepath.Base(dir.Name()) == "Unreadable" {
				return nil, &fs.PathError{Op: "readdirent", Path: dir.Name(), Err: syscall.EIO}
			}
			return readDir(dir)
		}
	})
	run(t, w)

	for i, what := range []string{"a missing directory", "an unreadable directory", "a directory without the video"} {
		before := recordNames(t, store, insts[i])
		if _, err := w.List(t.Context(), insts[i], mediawrite.ListOptions{}); err == nil {
			t.Errorf("%s: List succeeded, want an error", what)
		} else if errors.Is(err, mediawrite.ErrRootUnavailable) {
			t.Errorf("%s: List = %v, want a path error", what, err)
		}
		if got := recordNames(t, store, insts[i]); !slices.Equal(got, before) || len(got) != 1 {
			t.Errorf("%s: records %q after List, want %q", what, got, before)
		}
	}
}

func TestSubListedVttNever(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Movie")
	for _, f := range []string{"Movie.mkv", "Movie.en.sub", "Movie.en.idx", "Movie.en.vtt", "Movie.fr.srt", "Movie.en.srt.tmp"} {
		writeFile(t, filepath.Join(dir, f), "x")
	}
	store := openStore(t)
	inst := seed(t, store, filepath.Join(dir, "Movie.mkv"))[0]
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)
	inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(inv); !slices.Equal(got, []string{"Movie.en.sub", "Movie.fr.srt"}) {
		t.Errorf("List = %q, want the .sub and the .srt", got)
	}
	if len(inv.Unparsed) != 0 {
		t.Errorf("unparsed = %q, want none: .vtt and .idx are not on-disk subtitles", inv.Unparsed)
	}
}

func TestListRefusesSymlinkedName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b := filepath.Join(dir, "b")
	writeFile(t, filepath.Join(b, "Movie", "Movie.mkv"), "video")
	writeFile(t, filepath.Join(dir, "outside.srt"), srtOf("outside"))
	if err := os.Symlink(filepath.Join(dir, "outside.srt"), filepath.Join(b, "Movie", "Movie.en.srt")); err != nil {
		t.Fatal(err)
	}
	store := openStore(t)
	inst := seed(t, store, filepath.Join(b, "Movie", "Movie.mkv"))[0]
	var reads atomic.Int32
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, func(f *mediawrite.Faults) {
		openRead := f.OpenRead
		f.OpenRead = func(dir *os.Root, name string) (*os.File, fs.FileInfo, error) {
			reads.Add(1)
			return openRead(dir, name)
		}
	})
	run(t, w)
	inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Files) != 0 || len(inv.Unparsed) != 0 || reads.Load() != 0 {
		t.Errorf("a symlinked subtitle listed as %q / %q with %d reads, want it never read or listed", names(inv), inv.Unparsed, reads.Load())
	}
}

// A key held when its series loses its id keeps its file: List keeps a
// record whose file is gone or renamed, and Retime and Delete refuse with
// ErrInvalidRef, answering not_found, writing nothing.
func TestHeldKeyKeepsRecordsAndRefusesWrites(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	videos := []string{filepath.Join(dir, "E01.mkv"), filepath.Join(dir, "E02.mkv"), filepath.Join(dir, "E03.mkv")}
	for _, v := range videos {
		writeFile(t, v, "video")
	}
	store := openStore(t)
	insts, keys := seedKeys(t, store, videos...)
	kept := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
	gone := landRecord(t, store, insts[1], keys[1], filepath.Join(dir, "E02.en.srt"), srtOf("ours"))
	if err := os.Remove(filepath.Join(dir, gone.Name)); err != nil {
		t.Fatal(err)
	}
	renamed := landRecord(t, store, insts[2], keys[2], filepath.Join(dir, "E03.en.srt"), srtOf("ours"))
	if err := os.Rename(filepath.Join(dir, renamed.Name), filepath.Join(dir, "E03.zh.srt")); err != nil {
		t.Fatal(err)
	}
	p, err := store.BeginPass(t.Context(), "sonarr", statedb.PassScope{})
	if err != nil {
		t.Fatal(err)
	}
	idless := showRoot
	idless.External = media.ExternalIDs{}
	if err := store.ObserveItems(t.Context(), "sonarr", p, idless, episodes(videos)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishPass(t.Context(), "sonarr", p, true, statedb.PassEnd{}); err != nil {
		t.Fatal(err)
	}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)

	if _, err := w.List(t.Context(), insts[1], mediawrite.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := recordNames(t, store, insts[1]); !slices.Equal(got, []string{gone.Name}) {
		t.Errorf("records %q under a held key, want the gone file's kept", got)
	}
	inv, err := w.List(t.Context(), insts[2], mediawrite.ListOptions{})
	if err != nil {
		t.Errorf("List of a held key's renamed subtitle = %v, want nil", err)
	}
	if got := recordNames(t, store, insts[2]); !slices.Equal(got, []string{renamed.Name}) {
		t.Errorf("records %q under a held key, want the renamed file's kept unmoved", got)
	}
	wantUnmovedRename(t, store, insts[2], inv, "E03.zh.srt")
	ref, err := mediawrite.DecodeRef(insts[0], kept.Name)
	if err != nil {
		t.Fatal(err)
	}
	expect := mediawrite.Expectation{Generation: kept.Generation, SHA256: kept.Identity.SHA256}
	_, rerr := w.Retime(t.Context(), ref, expect, timing.Shift{Ms: 1000}, nil)
	derr := w.Delete(t.Context(), ref, expect)
	for name, err := range map[string]error{"Retime": rerr, "Delete": derr} {
		if !errors.Is(err, mediawrite.ErrInvalidRef) || codeOf(err) != httpwire.CodeNotFound {
			t.Errorf("%s = %v, code %q; want ErrInvalidRef, not_found", name, err, codeOf(err))
		}
	}
	if pending, err := store.PendingWrites(t.Context()); err != nil || len(pending) != 0 {
		t.Errorf("pending writes %v, %v; want none", pending, err)
	}
	if got := readFile(t, filepath.Join(dir, kept.Name)); got != srtOf("ours") {
		t.Errorf("the kept file holds %q", got)
	}
}

// wantUnmovedRename fails t unless inv, List's answer for inst after its
// record could not follow the rename to name, lists as managed only names
// the store records and does not offer name as the user's file.
func wantUnmovedRename(t *testing.T, store *statedb.Store, inst statedb.InstanceID, inv mediawrite.Inventory, name string) {
	t.Helper()
	recorded := recordNames(t, store, inst)
	for _, f := range inv.Files {
		if f.Managed && !slices.Contains(recorded, f.Name) {
			t.Errorf("List serves %s as managed, which the store does not record (records %q)", f.Name, recorded)
		}
		if !f.Managed && f.Name == name {
			t.Errorf("List serves the record's renamed file %s as the user's", name)
		}
	}
}

// Under a preserved root, whose files may no longer be their keys', List
// keeps a record whose file is gone or renamed, and Retime and Delete
// refuse with ErrOrderUnavailable, answering order_unavailable, writing
// nothing.
func TestPreservedRootKeepsRecordsAndRefusesWrites(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	videos := []string{filepath.Join(dir, "E01.mkv"), filepath.Join(dir, "E02.mkv"), filepath.Join(dir, "E03.mkv")}
	for _, v := range videos {
		writeFile(t, v, "video")
	}
	store := openStore(t)
	insts, keys := seedKeys(t, store, videos...)
	kept := landRecord(t, store, insts[0], keys[0], filepath.Join(dir, "E01.en.srt"), srtOf("ours"))
	gone := landRecord(t, store, insts[1], keys[1], filepath.Join(dir, "E02.en.srt"), srtOf("ours"))
	if err := os.Remove(filepath.Join(dir, gone.Name)); err != nil {
		t.Fatal(err)
	}
	renamed := landRecord(t, store, insts[2], keys[2], filepath.Join(dir, "E03.en.srt"), srtOf("ours"))
	if err := os.Rename(filepath.Join(dir, renamed.Name), filepath.Join(dir, "E03.zh.srt")); err != nil {
		t.Fatal(err)
	}
	p, err := store.BeginPass(t.Context(), "sonarr", statedb.PassScope{})
	if err != nil {
		t.Fatal(err)
	}
	preserved := showRoot
	preserved.Outcome = mediasource.Outcome{Preserved: true}
	if err := store.ObserveItems(t.Context(), "sonarr", p, preserved, []mediasource.Item{{Native: "ea"}, {Native: "eb"}, {Native: "ec"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishPass(t.Context(), "sonarr", p, true, statedb.PassEnd{}); err != nil {
		t.Fatal(err)
	}
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)

	if _, err := w.List(t.Context(), insts[1], mediawrite.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := recordNames(t, store, insts[1]); !slices.Equal(got, []string{gone.Name}) {
		t.Errorf("records %q under a preserved root, want the gone file's kept", got)
	}
	inv, err := w.List(t.Context(), insts[2], mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := recordNames(t, store, insts[2]); !slices.Equal(got, []string{renamed.Name}) {
		t.Errorf("records %q under a preserved root, want the renamed file's kept unmoved", got)
	}
	wantUnmovedRename(t, store, insts[2], inv, "E03.zh.srt")
	ref, err := mediawrite.DecodeRef(insts[0], kept.Name)
	if err != nil {
		t.Fatal(err)
	}
	expect := mediawrite.Expectation{Generation: kept.Generation, SHA256: kept.Identity.SHA256}
	_, rerr := w.Retime(t.Context(), ref, expect, timing.Shift{Ms: 1000}, nil)
	derr := w.Delete(t.Context(), ref, expect)
	for name, err := range map[string]error{"Retime": rerr, "Delete": derr} {
		if !errors.Is(err, mediawrite.ErrOrderUnavailable) || codeOf(err) != "order_unavailable" {
			t.Errorf("%s = %v, code %q; want ErrOrderUnavailable, order_unavailable", name, err, codeOf(err))
		}
	}
	if pending, err := store.PendingWrites(t.Context()); err != nil || len(pending) != 0 {
		t.Errorf("pending writes %v, %v; want none", pending, err)
	}
	if got := readFile(t, filepath.Join(dir, kept.Name)); got != srtOf("ours") {
		t.Errorf("the kept file holds %q", got)
	}
}

// When the app renames a video it rebuilds its subtitles' suffixes in its
// own grammar: List moves each record and baseline to the file holding its
// bytes, and drops the record of a file left under the old stem.
func TestListFollowsRenamedSubtitles(t *testing.T) {
	t.Parallel()
	b := filepath.Join(t.TempDir(), "b")
	dir := filepath.Join(b, "Show")
	store := openStore(t)
	pass := func(video string) {
		t.Helper()
		writeFile(t, video, "video")
		item := episodes([]string{video})
		item[0].Variant = "f1"
		p, err := store.BeginPass(t.Context(), "sonarr", statedb.PassScope{})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.ObserveItems(t.Context(), "sonarr", p, showRoot, item); err != nil {
			t.Fatal(err)
		}
		if _, err := store.FinishPass(t.Context(), "sonarr", p, true, statedb.PassEnd{}); err != nil {
			t.Fatal(err)
		}
	}
	pass(filepath.Join(dir, "E01.mkv"))
	row, found, err := store.ItemRow(t.Context(), episodeKey(t, 1))
	if err != nil || !found || row.Inst == 0 {
		t.Fatalf("ItemRow = %v, %v, %v", row.Inst, found, err)
	}
	inst := row.Inst
	landRecordAs(t, store, inst, episodeKey(t, 1), filepath.Join(dir, "E01.zh-CN.srt"), srtOf("region"), mustTag("zh-CN"))
	landRecord(t, store, inst, episodeKey(t, 1), filepath.Join(dir, "E01.en.2.srt"), srtOf("second"))
	landRecord(t, store, inst, episodeKey(t, 1), filepath.Join(dir, "E01.en.srt"), srtOf("left"))
	for from, to := range map[string]string{"E01.mkv": "E02.mkv", "E01.zh-CN.srt": "E02.CN.zh.srt", "E01.en.2.srt": "E02.srt"} {
		if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	pass(filepath.Join(dir, "E02.mkv"))
	w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, nil)
	run(t, w)

	inv, err := w.List(t.Context(), inst, mediawrite.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		content string
		tag     language.Tag
	}{"E02.CN.zh.srt": {srtOf("region"), mustTag("zh-CN")}, "E02.srt": {srtOf("second"), enTag}}
	if got := recordNames(t, store, inst); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(maps.Keys(want))) {
		t.Errorf("records %q, want %q", got, slices.Sorted(maps.Keys(want)))
	}
	for name, w := range want {
		cues, found, err := store.Baseline(t.Context(), inst, name)
		parsed, perr := timing.ParseCues([]byte(w.content))
		if err != nil || perr != nil || !found || !bytes.Equal(timing.AppendCues(nil, cues), timing.AppendCues(nil, parsed)) {
			t.Errorf("Baseline(%s) = found %v (%v), want the baseline of its own file moved", name, found, err)
		}
	}
	if len(inv.Files) != len(want) {
		t.Fatalf("List = %q, want %d files", names(inv), len(want))
	}
	for _, f := range inv.Files {
		if w, ok := want[f.Name]; !ok || !f.Managed || f.Tag != w.tag {
			t.Errorf("%s listed managed %v as %v, want managed %v", f.Name, f.Managed, f.Tag, w.tag)
		}
	}
}

// TestListFollowsOnlyACertainRename: a record follows its bytes to the one
// entry holding them, whatever its mtime; two holders, two records one
// entry could be, a name now holding other bytes, an unreadable holder and
// a pending write keep it under its name.
func TestListFollowsOnlyACertainRename(t *testing.T) {
	t.Parallel()
	type setup struct {
		dir   string
		rec   statedb.FileRecord
		store *statedb.Store
		key   media.Key
		inst  statedb.InstanceID
	}
	rename := func(t *testing.T, dir, from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	copyLater := func(t *testing.T, s *setup, to string) {
		t.Helper()
		copied := filepath.Join(s.dir, to)
		writeFile(t, copied, srtOf("ours"))
		later := time.Unix(0, s.rec.Identity.MtimeNs).Add(time.Hour)
		if err := os.Chtimes(copied, later, later); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		change func(*testing.T, *setup)
		inject func(*mediawrite.Faults)
		name   string
		// records are the record names List leaves; moved is the one it
		// lists as managed, "" when every record stays under its name.
		records []string
		moved   string
	}{
		{name: "a copy with its own mtime", records: []string{"E01.en.keep.srt"}, moved: "E01.en.keep.srt", change: func(t *testing.T, s *setup) {
			copyLater(t, s, "E01.en.keep.srt")
			if err := os.Remove(filepath.Join(s.dir, s.rec.Name)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "two holders", records: []string{"E01.en.srt"}, change: func(t *testing.T, s *setup) {
			rename(t, s.dir, s.rec.Name, "E01.en.a.srt")
			if err := os.Link(filepath.Join(s.dir, "E01.en.a.srt"), filepath.Join(s.dir, "E01.en.b.srt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a rename and a copy with its own mtime", records: []string{"E01.en.srt"}, change: func(t *testing.T, s *setup) {
			rename(t, s.dir, s.rec.Name, "E01.en.a.srt")
			copyLater(t, s, "E01.en.b.srt")
		}},
		{name: "two records one entry could be", records: []string{"E01.en.srt", "E01.en.2.srt"}, change: func(t *testing.T, s *setup) {
			landRecord(t, s.store, s.inst, s.key, filepath.Join(s.dir, "E01.en.2.srt"), srtOf("ours"))
			rename(t, s.dir, s.rec.Name, "E01.en.a.srt")
			if err := os.Remove(filepath.Join(s.dir, "E01.en.2.srt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the old name holding other bytes", records: []string{"E01.en.srt"}, change: func(t *testing.T, s *setup) {
			rename(t, s.dir, s.rec.Name, "E01.en.old.srt")
			writeFile(t, filepath.Join(s.dir, s.rec.Name), srtOf("another edition"))
		}},
		{name: "an unreadable holder", records: []string{"E01.en.srt"}, change: func(t *testing.T, s *setup) {
			rename(t, s.dir, s.rec.Name, "E01.zh.srt")
		}, inject: func(f *mediawrite.Faults) {
			f.OpenRead = func(_ *os.Root, name string) (*os.File, fs.FileInfo, error) {
				return nil, nil, &fs.PathError{Op: "openat", Path: name, Err: syscall.EACCES}
			}
		}},
		{name: "a pending write", records: []string{"E01.en.srt"}, change: func(t *testing.T, s *setup) {
			rename(t, s.dir, s.rec.Name, "E01.zh.srt")
			if err := s.store.BeginDelete(t.Context(), videoOf(t, s.store, s.inst), s.inst, "E01.de.srt", [32]byte{1}); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := filepath.Join(t.TempDir(), "b")
			s := &setup{dir: filepath.Join(b, "Show"), store: openStore(t)}
			video := filepath.Join(s.dir, "E01.mkv")
			writeFile(t, video, "video")
			insts, keys := seedKeys(t, s.store, video)
			s.inst, s.key = insts[0], keys[0]
			s.rec = landRecord(t, s.store, s.inst, keys[0], filepath.Join(s.dir, "E01.en.srt"), srtOf("ours"))
			w := newWriter(t, mediawrite.Deps{Store: s.store, Roots: rootsOf(b)}, tc.inject)
			run(t, w)
			before, err := w.List(t.Context(), s.inst, mediawrite.ListOptions{})
			if err != nil || len(before.Files) != 1 {
				t.Fatalf("List before = %q, %v", names(before), err)
			}
			tc.change(t, s)

			inv, err := w.List(t.Context(), s.inst, mediawrite.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := recordNames(t, s.store, s.inst); !slices.Equal(got, tc.records) {
				t.Errorf("records = %q, want %q", got, tc.records)
			}
			for _, name := range tc.records {
				if _, found, err := s.store.Baseline(t.Context(), s.inst, name); err != nil || !found {
					t.Errorf("baseline of %s found %v (%v), want it kept", name, found, err)
				}
			}
			for _, f := range inv.Files {
				if f.Managed != (f.Name == tc.moved) || slices.Contains(tc.records, f.Name) && f.Name != tc.moved {
					t.Errorf("%s listed managed %v, want only %q listed managed", f.Name, f.Managed, tc.moved)
				}
			}
			if tc.moved != "" {
				return
			}
			err = w.Delete(t.Context(), before.Files[0].File, before.Files[0].Expect)
			if err == nil || tc.inject == nil && !errors.Is(err, mediawrite.ErrExpectation) {
				t.Errorf("Delete from the listing before = %v, want ErrExpectation", err)
			}
			if got := recordNames(t, s.store, s.inst); !slices.Equal(got, tc.records) {
				t.Errorf("records after the refused Delete = %q, want %q", got, tc.records)
			}
		})
	}
}

// TestWriteAfterTheVideoMoved: the app moves a video and its subtitle to
// another directory while a List or a Deliver reads the old one, and the
// scan stores the new path before the write: the record of the moved
// subtitle is neither dropped, renamed nor overwritten, and the next
// listing finds it managed beside the video.
func TestWriteAfterTheVideoMoved(t *testing.T) {
	t.Parallel()
	cases := []struct {
		before func(t *testing.T, from, to string)
		write  func(t *testing.T, w *mediawrite.Writer, rec statedb.FileRecord)
		name   string
	}{
		{name: "a dropped record", before: func(t *testing.T, from, to string) {
			if err := os.Rename(filepath.Join(from, "E01.en.srt"), filepath.Join(to, "E01.en.srt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a followed rename", before: func(t *testing.T, from, to string) {
			if err := os.Link(filepath.Join(from, "E01.en.srt"), filepath.Join(to, "E01.en.srt")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(from, "E01.en.srt"), filepath.Join(from, "E01.en.2.srt")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a delivery", before: func(t *testing.T, from, to string) {
			if err := os.Rename(filepath.Join(from, "E01.en.srt"), filepath.Join(to, "E01.en.srt")); err != nil {
				t.Fatal(err)
			}
		}, write: func(t *testing.T, w *mediawrite.Writer, rec statedb.FileRecord) {
			if _, err := w.Deliver(t.Context(), delivery(t, rec.Inst, "another")); !errors.Is(err, mediawrite.ErrExpectation) {
				t.Errorf("Deliver = %v, want ErrExpectation", err)
			}
		}},
		{name: "a read for sync", before: func(t *testing.T, from, to string) {
			if err := os.Rename(filepath.Join(from, "E01.en.srt"), filepath.Join(to, "E01.en.srt")); err != nil {
				t.Fatal(err)
			}
		}, write: func(t *testing.T, w *mediawrite.Writer, rec statedb.FileRecord) {
			if _, err := w.Current(t.Context(), mediawrite.RefOf(rec), expectOf(rec)); !errors.Is(err, mediawrite.ErrExpectation) {
				t.Errorf("Current = %v, want ErrExpectation", err)
			}
		}},
	}
	// filePass is a complete pass seeing the one episode's file, by its
	// file id, at video.
	filePass := func(t *testing.T, s *statedb.Store, video string) {
		t.Helper()
		p, err := s.BeginPass(t.Context(), "sonarr", statedb.PassScope{})
		if err != nil {
			t.Fatal(err)
		}
		items := episodes([]string{video})
		items[0].Variant = "f1"
		if err := s.ObserveItems(t.Context(), "sonarr", p, showRoot, items); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, statedb.PassEnd{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := filepath.Join(t.TempDir(), "b")
			from, to := filepath.Join(b, "Show"), filepath.Join(b, "Moved")
			if err := os.MkdirAll(to, 0o755); err != nil {
				t.Fatal(err)
			}
			store := openStore(t)
			writeFile(t, filepath.Join(from, "E01.mkv"), "video")
			filePass(t, store, filepath.Join(from, "E01.mkv"))
			key := episodeKey(t, 1)
			row, found, err := store.ItemRow(t.Context(), key)
			if err != nil || !found {
				t.Fatalf("ItemRow = found %v, %v", found, err)
			}
			insts := []statedb.InstanceID{row.Inst}
			rec := landRecord(t, store, insts[0], key, filepath.Join(from, "E01.en.srt"), srtOf("ours"))
			var moved atomic.Bool
			w := newWriter(t, mediawrite.Deps{Store: store, Roots: rootsOf(b)}, func(f *mediawrite.Faults) {
				read := f.ReadDir
				f.ReadDir = func(dir *os.Root) ([]fs.DirEntry, error) {
					if moved.Swap(true) {
						return read(dir)
					}
					tc.before(t, from, to)
					entries, err := read(dir)
					if err := os.Rename(filepath.Join(from, "E01.mkv"), filepath.Join(to, "E01.mkv")); err != nil {
						t.Fatal(err)
					}
					filePass(t, store, filepath.Join(to, "E01.mkv"))
					return entries, err
				}
			})
			run(t, w)
			if tc.write != nil {
				tc.write(t, w, rec)
			}
			inv, err := w.List(t.Context(), insts[0], mediawrite.ListOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := recordNames(t, store, insts[0]); !slices.Equal(got, []string{"E01.en.srt"}) {
				t.Errorf("records = %q, want the moved E01.en.srt's", got)
			}
			if _, found, err := store.Baseline(t.Context(), insts[0], "E01.en.srt"); err != nil || !found {
				t.Errorf("baseline of E01.en.srt found %v (%v), want it kept", found, err)
			}
			if len(inv.Files) != 1 || !inv.Files[0].Managed || inv.Files[0].Name != "E01.en.srt" || inv.Files[0].Expect.SHA256 != rec.Identity.SHA256 {
				t.Errorf("List = %+v, want E01.en.srt managed with its own bytes", inv.Files)
			}
		})
	}
}
