package servertest

import (
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/subflux/internal/mediaserver"
)

// Tree is subflux's own directories as a mediaserver.Dir: each of dirs
// and every parent of one is a directory, and every other path is absent.
func Tree(dirs ...string) mediaserver.Dir {
	t := tree{}
	for _, d := range dirs {
		for ; d != "/" && d != "."; d = path.Dir(d) {
			t[d] = true
		}
	}
	return &t
}

type tree map[string]bool

func (t tree) ReadDir(name string) ([]fs.DirEntry, error) {
	if !t[name] {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	var out []fs.DirEntry
	for d := range t {
		if path.Dir(d) == name {
			out = append(out, fs.FileInfoToDirEntry(dirInfo(path.Base(d))))
		}
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return out, nil
}

func (t tree) Stat(name string) (fs.FileInfo, error) {
	if !t[name] {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	return dirInfo(path.Base(name)), nil
}

type dirInfo string

func (d dirInfo) Name() string     { return string(d) }
func (dirInfo) Size() int64        { return 0 }
func (dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (dirInfo) ModTime() time.Time { return time.Time{} }
func (dirInfo) IsDir() bool        { return true }
func (dirInfo) Sys() any           { return nil }
