package mediaserver

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// dirFake is subflux's local tree: each directory's entries, which Stat
// answers too, ReadDir's and Stat's errors, and the mode Stat answers for a
// path that is neither (a link's target, a file).
type dirFake struct {
	entries  map[string][]fakeEntry
	errs     map[string]error
	statErrs map[string]error
	stats    map[string]fs.FileMode
	reads    []string
}

type fakeEntry struct {
	name string
	mode fs.FileMode
}

func (d *dirFake) ReadDir(name string) ([]fs.DirEntry, error) {
	d.reads = append(d.reads, name)
	if err := d.errs[name]; err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	es, ok := d.entries[name]
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]fs.DirEntry, len(es))
	for i, e := range es {
		out[i] = fs.FileInfoToDirEntry(fakeInfo(e))
	}
	return out, nil
}

func (d *dirFake) Stat(name string) (fs.FileInfo, error) {
	if err := d.statErrs[name]; err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if m, ok := d.stats[name]; ok {
		return fakeInfo{name: path.Base(name), mode: m}, nil
	}
	if _, ok := d.entries[name]; ok {
		return fakeInfo{name: path.Base(name), mode: fs.ModeDir}, nil
	}
	for _, e := range d.entries[path.Dir(name)] {
		if e.name == path.Base(name) && e.mode&fs.ModeSymlink == 0 {
			return fakeInfo(e), nil
		}
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

type fakeInfo fakeEntry

func (i fakeInfo) Name() string      { return i.name }
func (fakeInfo) Size() int64         { return 0 }
func (i fakeInfo) Mode() fs.FileMode { return i.mode }
func (fakeInfo) ModTime() time.Time  { return time.Time{} }
func (i fakeInfo) IsDir() bool       { return i.mode.IsDir() }
func (fakeInfo) Sys() any            { return nil }
func dirs(names ...string) []fakeEntry {
	out := make([]fakeEntry, len(names))
	for i, n := range names {
		out[i] = fakeEntry{name: n, mode: fs.ModeDir}
	}
	return out
}

// folders gives each path its own library, named by its position.
func folders(paths ...string) []Folder {
	out := make([]Folder, len(paths))
	for i, p := range paths {
		out[i] = Folder{Path: ServerText(p), Library: string(rune('a' + i))}
	}
	return out
}

func noDir() *dirFake { return &dirFake{} }

// wantTarget fails unless local resolves to exactly path.
func wantTarget(t *testing.T, r *resolution, local, path string) {
	t.Helper()
	l := r.lookup(local)
	if l.kind != lookupTarget || l.target.Path != ServerText(path) {
		t.Errorf("lookup(%q) = kind %d target %q, want target %q", local, l.kind, l.target.Path, path)
	}
}

func wantKind(t *testing.T, r *resolution, local string, kind lookupKind) lookup {
	t.Helper()
	l := r.lookup(local)
	if l.kind != kind {
		t.Errorf("lookup(%q) = kind %d target %q, want kind %d", local, l.kind, l.target.Path, kind)
	}
	return l
}

func readPaths(t *testing.T, name string) (locations, files []string) {
	t.Helper()
	b, err := os.ReadFile("testdata/probe/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Locations, Files []string }
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v.Locations, v.Files
}

func TestResolveProbeLayout(t *testing.T) {
	const media = "/mnt/media"
	for _, c := range []struct{ name, file, root string }{
		{"plex", "plex-paths.json", "/data/plexmedia"},
		{"jellyfin", "jellyfin-paths.json", "/srv/jfmedia"},
	} {
		t.Run(c.name, func(t *testing.T) {
			locs, files := readPaths(t, c.file)
			roots := []string{media + "/movies", media + "/tv", media + "/x/Movies", media + "/y/Movies"}
			r := resolve(roots, nil, folders(locs...), noDir(), nil)
			if r.uncertain() || len(r.pairs) != 4 {
				t.Fatalf("pairs %v unpaired %v, want 4 pairs and certain", r.pairs, r.unpaired)
			}
			if len(files) != 9 {
				t.Fatalf("%d recorded files, want 9", len(files))
			}
			for _, f := range files {
				wantTarget(t, r, media+strings.TrimPrefix(f, c.root), f)
			}
		})
		t.Run(c.name+" one root", func(t *testing.T) {
			locs, files := readPaths(t, c.file)
			d := &dirFake{entries: map[string][]fakeEntry{media: dirs("movies", "tv", "x", "y")}}
			r := resolve([]string{media}, nil, folders(locs...), d, nil)
			want := []ServerText{ServerText(c.root + "/x/Movies"), ServerText(c.root + "/y/Movies")}
			if !r.uncertain() || !slices.Equal(r.unpaired, want) {
				t.Errorf("unpaired %v, want uncertain with %v", r.unpaired, want)
			}
			wantKind(t, r, media+strings.TrimPrefix(files[0], c.root), lookupUncertain)
		})
	}
	t.Run("two rounds", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/b": dirs("Movies", "TV")}}
		r := resolve([]string{"/a/Movies", "/b"}, nil, folders("/data/Movies", "/data/TV"), d, nil)
		wantPairs := []pairing{{"/a/Movies", "/data/Movies"}, {"/b/TV", "/data/TV"}}
		if !slices.Equal(r.pairs, wantPairs) || r.uncertain() || len(r.ambiguous) != 0 {
			t.Errorf("pairs %v ambiguous %v unpaired %v, want %v and certain", r.pairs, r.ambiguous, r.unpaired, wantPairs)
		}
		wantTarget(t, r, "/a/Movies/Film/Film.mkv", "/data/Movies/Film/Film.mkv")
		wantTarget(t, r, "/b/TV/Show/S01E01.mkv", "/data/TV/Show/S01E01.mkv")
		wantKind(t, r, "/b/Movies/Film/Film.mkv", lookupNotHeld)
		if !slices.Equal(r.unmatched, []string{"/b/Movies"}) {
			t.Errorf("unmatched %v, want [/b/Movies]", r.unmatched)
		}
	})
	t.Run("round two never takes a contested folder", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/c": dirs("Movies")}}
		r := resolve([]string{"/a/Movies", "/b/Movies", "/c"}, nil, folders("/data/Movies"), d, nil)
		l := wantKind(t, r, "/c/Movies/Film/Film.mkv", lookupAmbiguous)
		if want := []string{"/a/Movies", "/b/Movies", "/c/Movies"}; !slices.Equal(l.amb.units, want) || !slices.Equal(l.amb.folders, []ServerText{"/data/Movies"}) {
			t.Errorf("ambiguity %+v, want units %v over /data/Movies", l.amb, want)
		}
		wantKind(t, r, "/a/Movies/Film/Film.mkv", lookupAmbiguous)
	})
}

func TestResolveAmbiguous(t *testing.T) {
	r := resolve([]string{"/local/a/Movies", "/local/b/Movies"}, nil, folders("/srv/x/Movies", "/srv/y/Movies"), noDir(), nil)
	for _, root := range []string{"/local/a/Movies", "/local/b/Movies"} {
		l := wantKind(t, r, root+"/Film/Film.mkv", lookupAmbiguous)
		if want := []ServerText{"/srv/x/Movies", "/srv/y/Movies"}; l.amb.unit != root || !slices.Equal(l.amb.folders, want) {
			t.Errorf("%s: ambiguity %+v, want unit %s over %v", root, l.amb, root, want)
		}
	}
	if len(r.pairs) != 0 {
		t.Errorf("pairs %v, want none", r.pairs)
	}
}

func TestResolveUncertain(t *testing.T) {
	r := resolve([]string{"/incoming/Movies"}, nil, folders("/srv/Archive", "/srv/Movies"), noDir(), nil)
	if !r.uncertain() || !slices.Equal(r.unpaired, []ServerText{"/srv/Archive"}) {
		t.Errorf("unpaired %v, want uncertain with [/srv/Archive]", r.unpaired)
	}
	wantKind(t, r, "/incoming/Movies/Film/Film.mkv", lookupUncertain)
	wantKind(t, r, "/elsewhere/Film.mkv", lookupUncertain)
	t.Run("nested folder is accounted for", func(t *testing.T) {
		r := resolve([]string{"/media/Movies"}, nil, folders("/data/Movies", "/data/Movies/Kids"), kidsDir(), nil)
		if r.uncertain() {
			t.Errorf("unpaired %v, want certain", r.unpaired)
		}
		wantTarget(t, r, "/media/Movies/Kids/Film/Film.mkv", "/data/Movies/Kids/Film/Film.mkv")
	})
	t.Run("nested folder subflux has no directory for", func(t *testing.T) {
		r := resolve([]string{"/media/Movies"}, nil, folders("/data/Movies", "/data/Movies/Kids"), noDir(), nil)
		if !r.uncertain() || !slices.Equal(r.unpaired, []ServerText{"/data/Movies/Kids"}) {
			t.Errorf("unpaired %v, want uncertain with [/data/Movies/Kids]", r.unpaired)
		}
		wantKind(t, r, "/media/Movies/Film/Film.mkv", lookupUncertain)
	})
	t.Run("nested folder subflux cannot read", func(t *testing.T) {
		d := &dirFake{statErrs: map[string]error{"/media/Movies/Kids": fs.ErrPermission}}
		r := resolve([]string{"/media/Movies"}, nil, folders("/data/Movies", "/data/Movies/Kids"), d, nil)
		if r.decided() || r.unreadable != "/media/Movies" {
			t.Errorf("decided %v unreadable %q, want undecided naming subflux's /media/Movies", r.decided(), r.unreadable)
		}
		wantKind(t, r, "/media/Movies/Film/Film.mkv", lookupRootsUnknown)
	})
}

// TestResolveNestedRelocatedRoot: subflux's /local/Movies is mounted on the
// server at /srv/Library/Archive, inside the folder /local/Library pairs
// with, while a separate /srv/Movies shares its name. Names alone would send
// /local/Movies to /srv/Movies; with no Archive directory under
// /local/Library the nested folder may be that root, so the server is
// uncertain and names it by its number in the server's list.
func TestResolveNestedRelocatedRoot(t *testing.T) {
	reported := folders("/srv/Library/Archive", "/srv/Library", "/srv/Movies")
	d := &dirFake{entries: map[string][]fakeEntry{"/local/Library": dirs("Films")}}
	r := resolve([]string{"/local/Library", "/local/Movies"}, nil, reported, d, nil)
	if !r.uncertain() || !slices.Equal(r.unpaired, []ServerText{"/srv/Library/Archive"}) {
		t.Fatalf("unpaired %v, want uncertain with [/srv/Library/Archive]", r.unpaired)
	}
	if got := r.numbers(r.unpaired); !slices.Equal(got, []int{1}) {
		t.Errorf("numbers %v, want [1]", got)
	}
	wantKind(t, r, "/local/Movies/Film/Film.mkv", lookupUncertain)
	wantKind(t, r, "/local/Library/Films/Film/Film.mkv", lookupUncertain)

	// An empty Archive is what a root mounted inside /local/Library leaves
	// in the parent share, its mount point, so it proves nothing.
	d.entries["/local/Library"] = dirs("Archive", "Films")
	d.entries["/local/Library/Archive"] = nil
	if r := resolve([]string{"/local/Library", "/local/Movies"}, nil, reported, d, nil); !r.uncertain() {
		t.Errorf("unpaired %v with an empty /local/Library/Archive, want uncertain", r.unpaired)
	}
	d.entries["/local/Library/Archive"] = dirs("Film")
	if r := resolve([]string{"/local/Library", "/local/Movies"}, nil, reported, d, nil); r.uncertain() {
		t.Errorf("unpaired %v with /local/Library/Archive holding a film, want certain", r.unpaired)
	}
}

// TestResolveNestedIsAnotherRoot: a nested place under subflux's folder
// that is another of subflux's roots, reached by a link or a second mount
// of one share, is that root relocated, so the server stays uncertain.
func TestResolveNestedIsAnotherRoot(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"Library/Films", "Movies/Film"} {
		if err := os.MkdirAll(base+"/"+d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(base+"/Movies", base+"/Library/Archive"); err != nil {
		t.Fatal(err)
	}
	reported := folders("/srv/Library/Archive", "/srv/Library", "/srv/Movies")
	r := resolve([]string{base + "/Library", base + "/Movies"}, nil, reported, OSDir, nil)
	if !r.uncertain() {
		t.Errorf("unpaired %v with Archive being %s/Movies, want uncertain", r.unpaired, base)
	}
}

// TestResolveNestedUnreadable: a nested place subflux can't read leaves
// derivation undecided, naming subflux's own paired folder, never a path
// built from the server's nested folder.
func TestResolveNestedUnreadable(t *testing.T) {
	d := &dirFake{statErrs: map[string]error{"/local/Library/Archive": syscall.EIO}}
	r := resolve([]string{"/local/Library"}, nil, folders("/srv/Library/Archive", "/srv/Library"), d, nil)
	if r.unreadable != "/local/Library" {
		t.Errorf("unreadable %q, want subflux's own /local/Library", r.unreadable)
	}
}

// kidsDir is subflux's tree holding /media/Movies/Kids.
func kidsDir() *dirFake {
	return &dirFake{entries: map[string][]fakeEntry{"/media/Movies": dirs("Kids"), "/media/Movies/Kids": dirs("Film")}}
}

func TestResolveSegments(t *testing.T) {
	t.Run("root slash", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/": dirs("Movies", "TV")}}
		r := resolve([]string{"/"}, nil, folders("/srv/Movies", "/srv/TV"), d, nil)
		wantTarget(t, r, "/Movies/Film/Film.mkv", "/srv/Movies/Film/Film.mkv")
		wantTarget(t, r, "/TV/Show/S01E01.mkv", "/srv/TV/Show/S01E01.mkv")
	})
	t.Run("trailing names only", func(t *testing.T) {
		r := resolve([]string{"/media/Movies/Movies", "/local/TV"}, nil, folders("/data/Movies", "/media/TV"), noDir(), nil)
		wantTarget(t, r, "/media/Movies/Movies/Film/Film.mkv", "/data/Movies/Film/Film.mkv")
		wantTarget(t, r, "/local/TV/Show/S01E01.mkv", "/media/TV/Show/S01E01.mkv")
	})
	t.Run("library name deeper in the video path", func(t *testing.T) {
		r := resolve([]string{"/m/Films", "/m/TV"}, nil, folders("/data/Films", "/data/TV"), noDir(), nil)
		wantTarget(t, r, "/m/Films/TV/Film.mkv", "/data/Films/TV/Film.mkv")
	})
	t.Run("whole names only", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/m/MoviesHD": nil}}
		r := resolve([]string{"/m/MoviesHD", "/m/TV"}, nil, folders("/data/Movies", "/data/TV"), d, nil)
		if !r.uncertain() || !slices.Equal(r.unpaired, []ServerText{"/data/Movies"}) || !slices.Equal(r.empty, []string{"/m/MoviesHD"}) {
			t.Errorf("unpaired %v empty %v, want uncertain over [/data/Movies] with [/m/MoviesHD] empty", r.unpaired, r.empty)
		}
	})
	t.Run("folders breaking the path rule", func(t *testing.T) {
		bad := []string{"data/Movies", "/data/../Movies", "/data/a\nb", "/" + strings.Repeat("a", 4096)}
		r := resolve([]string{"/m/Movies"}, nil, folders(append(bad, "/data/Movies")...), noDir(), nil)
		if r.dropped != len(bad) || len(r.folders) != 1 || r.uncertain() {
			t.Errorf("dropped %d of %d, folders %v, unpaired %v", r.dropped, len(bad), r.folders, r.unpaired)
		}
		wantTarget(t, r, "/m/Movies/Film/Film.mkv", "/data/Movies/Film/Film.mkv")
		wantKind(t, r, "/m/Movies/Film\n.mkv", lookupRefused)
	})
}

func TestResolveNotHeld(t *testing.T) {
	r := resolve([]string{"/m/Movies"}, nil, folders("/data/Movies"), noDir(), nil)
	wantKind(t, r, "/elsewhere/Film/Film.mkv", lookupNotHeld)
	wantKind(t, r, "/m/MoviesHD/Film/Film.mkv", lookupNotHeld)
	wantTarget(t, r, "/m/Movies/Film/Film.mkv", "/data/Movies/Film/Film.mkv")
}

// TestResolveContainsByComponent: a root contains a path by whole
// components, so a name starting with ".." is inside it and a sibling
// sharing its prefix is not.
func TestResolveContainsByComponent(t *testing.T) {
	r := resolve([]string{"/data"}, nil, folders("/srv/data"), noDir(), nil)
	for _, tc := range []struct {
		local, want string
	}{
		{"/data/..foo/f.mkv", "/srv/data/..foo/f.mkv"},
		{"/data/f.mkv", "/srv/data/f.mkv"},
		{"/datax/f.mkv", ""},
	} {
		if tc.want == "" {
			wantKind(t, r, tc.local, lookupNotHeld)
		} else {
			wantTarget(t, r, tc.local, tc.want)
		}
	}
}

func TestResolveConfigured(t *testing.T) {
	ms := []mediasource.PathMapping{{From: "/srv", To: "/local"}}
	r := resolve(nil, nil, folders("/srv/a", "/elsewhere/b"), noDir(), ms)
	wantTarget(t, r, "/local/a/f.mkv", "/srv/a/f.mkv")
	wantTarget(t, r, "/elsewhere/b/f.mkv", "/elsewhere/b/f.mkv")
	wantKind(t, r, "/elsewhere/f.mkv", lookupNotHeld)
	l := wantKind(t, r, "/srv/a/f.mkv", lookupRefused)
	if _, ok := errors.AsType[*mediasource.AliasedPathError](l.err); !ok {
		t.Errorf("alias refused with %v, want an *AliasedPathError", l.err)
	}
	t.Run("the mapping wins over derivation", func(t *testing.T) {
		ms := []mediasource.PathMapping{{From: "/srv/x", To: "/local/a"}}
		r := resolve([]string{"/local/a"}, nil, folders("/srv/a", "/srv/x"), noDir(), ms)
		wantTarget(t, r, "/local/a/f.mkv", "/srv/x/f.mkv")
		if r.uncertain() {
			t.Errorf("unpaired %v, want a configured entry never uncertain", r.unpaired)
		}
	})
	t.Run("a root mapped outside every folder is unmatched", func(t *testing.T) {
		ms := []mediasource.PathMapping{{From: "/srv", To: "/local"}}
		r := resolve([]string{"/local", "/local/a/sub", "/other"}, nil, folders("/srv/a"), noDir(), ms)
		if want := []pairing{{"/local", "/srv"}, {"/local/a/sub", "/srv/a/sub"}}; !slices.Equal(r.pairs, want) {
			t.Errorf("pairs %v, want %v", r.pairs, want)
		}
		if !slices.Equal(r.unmatched, []string{"/other"}) {
			t.Errorf("unmatched %v, want [/other]", r.unmatched)
		}
	})
}

func TestResolveOwnersIdenticalAndNested(t *testing.T) {
	two := []Folder{{"/data/Kids", "1/movie"}, {"/data/Kids", "2/movie"}}
	nested := []Folder{{"/data/Movies", "3/movie"}, {"/data/Movies/Kids", "4/movie"}}
	for _, c := range []struct {
		name     string
		mappings []mediasource.PathMapping
	}{
		{"derived", nil},
		{"configured", []mediasource.PathMapping{{From: "/data", To: "/media"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := resolve([]string{"/media/Kids"}, nil, two, noDir(), c.mappings)
			l := wantKind(t, r, "/media/Kids/Film/Film.mkv", lookupTarget)
			if !slices.Equal(l.target.Owners, two) || l.target.Path != "/data/Kids/Film/Film.mkv" {
				t.Errorf("identical: %+v, want both owners in order", l.target)
			}
			r = resolve([]string{"/media/Movies"}, nil, nested, kidsDir(), c.mappings)
			l = wantKind(t, r, "/media/Movies/Kids/Film/Film.mkv", lookupTarget)
			if want := []Folder{nested[1], nested[0]}; !slices.Equal(l.target.Owners, want) || l.target.Path != "/data/Movies/Kids/Film/Film.mkv" {
				t.Errorf("nested: %+v, want owners %v", l.target, want)
			}
			l = wantKind(t, r, "/media/Movies/Film/Film.mkv", lookupTarget)
			if !slices.Equal(l.target.Owners, nested[:1]) {
				t.Errorf("outer: owners %v, want %v", l.target.Owners, nested[:1])
			}
		})
	}
}

func TestResolveRoundTwoDir(t *testing.T) {
	roots := []string{"/a/Movies", "/b"}
	fs2 := folders("/data/Movies", "/data/TV")
	const video = "/a/Movies/Film/Film.mkv"
	t.Run("unreadable root", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/b": nil}, errs: map[string]error{"/b": fs.ErrPermission}}
		r := resolve(roots, nil, fs2, d, nil)
		if r.unreadable != "/b" || r.decided() {
			t.Errorf("unreadable %q decided %v, want /b undecided", r.unreadable, r.decided())
		}
		wantKind(t, r, video, lookupRootsUnknown)
	})
	t.Run("unreadable link", func(t *testing.T) {
		d := &dirFake{entries: map[string][]fakeEntry{"/b": {{name: "TV", mode: fs.ModeSymlink}}}, statErrs: map[string]error{"/b/TV": fs.ErrPermission}}
		r := resolve(roots, nil, fs2, d, nil)
		if r.unreadable != "/b" {
			t.Errorf("unreadable %q, want /b", r.unreadable)
		}
	})
	for _, c := range []struct {
		name string
		d    *dirFake
	}{
		{"absent", &dirFake{}},
		{"hidden and files only", &dirFake{entries: map[string][]fakeEntry{"/b": {{name: ".snapshots", mode: fs.ModeDir}, {name: "notes.txt"}}}}},
		{"empty", &dirFake{entries: map[string][]fakeEntry{"/b": nil}}},
		{"a file", &dirFake{errs: map[string]error{"/b": errors.New("not a directory")}, stats: map[string]fs.FileMode{"/b": 0}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := resolve(roots, nil, fs2, c.d, nil)
			if !r.decided() || !r.uncertain() || !slices.Equal(r.unpaired, []ServerText{"/data/TV"}) || !slices.Equal(r.empty, []string{"/b"}) {
				t.Errorf("decided %v unpaired %v empty %v, want uncertain over [/data/TV] with /b empty", r.decided(), r.unpaired, r.empty)
			}
			if !slices.Equal(r.unmatched, []string{"/b"}) {
				t.Errorf("unmatched %v, want [/b]", r.unmatched)
			}
			wantKind(t, r, video, lookupUncertain)
		})
	}
	for _, c := range []struct {
		name string
		d    *dirFake
	}{
		{"holds TV", &dirFake{entries: map[string][]fakeEntry{"/b": dirs("TV")}}},
		{"link to a directory", &dirFake{entries: map[string][]fakeEntry{"/b": {{name: "TV", mode: fs.ModeSymlink}}}, stats: map[string]fs.FileMode{"/b/TV": fs.ModeDir}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := resolve(roots, nil, fs2, c.d, nil)
			if r.uncertain() || len(r.empty) != 0 {
				t.Errorf("unpaired %v empty %v, want certain", r.unpaired, r.empty)
			}
			wantTarget(t, r, video, "/data/Movies/Film/Film.mkv")
			wantTarget(t, r, "/b/TV/Show/S01E01.mkv", "/data/TV/Show/S01E01.mkv")
		})
	}
	t.Run("no folder left reads nothing", func(t *testing.T) {
		d := &dirFake{errs: map[string]error{"/b": fs.ErrPermission}}
		r := resolve(roots, nil, folders("/data/Movies"), d, nil)
		if len(d.reads) != 0 || !r.decided() || !slices.Equal(r.unmatched, []string{"/b"}) {
			t.Errorf("reads %v decided %v unmatched %v, want no read and /b unmatched", d.reads, r.decided(), r.unmatched)
		}
		wantTarget(t, r, video, "/data/Movies/Film/Film.mkv")
	})
}

func TestResolveRootsUnknown(t *testing.T) {
	fs2 := folders("/data/Movies")
	const video = "/a/Movies/Film/Film.mkv"
	for _, c := range []struct {
		name    string
		roots   []string
		unknown []media.SourceID
	}{
		{"a source not answered", []string{"/a/Movies"}, []media.SourceID{"tv", "down", "tv"}},
		{"no root", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := resolve(c.roots, c.unknown, fs2, noDir(), nil)
			if r.known || r.decided() || len(r.pairs) != 0 {
				t.Errorf("known %v decided %v pairs %v, want no derivation", r.known, r.decided(), r.pairs)
			}
			if want := slices.Compact(slices.Sorted(slices.Values(c.unknown))); !slices.Equal(r.unknown, want) {
				t.Errorf("unknown %v, want %v", r.unknown, want)
			}
			wantKind(t, r, video, lookupRootsUnknown)
			ms := []mediasource.PathMapping{{From: "/data", To: "/a"}}
			wantTarget(t, resolve(c.roots, c.unknown, fs2, noDir(), ms), video, "/data/Movies/Film/Film.mkv")
		})
	}
	wantTarget(t, resolve([]string{"/a/Movies"}, nil, fs2, noDir(), nil), video, "/data/Movies/Film/Film.mkv")
}
