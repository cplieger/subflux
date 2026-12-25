package library

import (
	"maps"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/store"
)

// Mapping turns a path as a source sees it into ours: From is the folder there,
// To the same folder here.
type Mapping struct {
	From string
	To   string
}

func folderOf(path string) string { return filepath.Dir(path) }

// place turns the paths of titles into ours and leaves out files whose path no
// file should have.
func (s *source) place(titles []store.Title) (refused int) {
	for i := range titles {
		t := &titles[i]
		if t.Folder = s.here(t.Folder); !sound(t.Folder) {
			t.Folder = ""
		}
		files := map[string]store.File{}
		for k, f := range t.Files {
			if f.Path = s.here(f.Path); !sound(f.Path) {
				refused++
				continue
			}
			files[k] = f
		}
		if len(files) == len(t.Files) {
			maps.Copy(t.Files, files)
			continue
		}
		t.Files = files
		for j := range t.Episodes {
			if _, there := files[t.Episodes[j].File]; !there {
				t.Episodes[j].File = ""
			}
		}
	}
	return refused
}

// here is path under the longest From it lies in, else path itself.
func (s *source) here(path string) string {
	out, longest := path, -1
	for _, m := range s.Paths {
		from := filepath.Clean(m.From)
		rel, err := filepath.Rel(from, path)
		if err == nil && filepath.IsLocal(rel) && len(from) > longest {
			out, longest = filepath.Join(m.To, rel), len(from)
		}
	}
	return out
}

// sound reports whether path can be a file here: whole, and without a sign that
// breaks a line or turns text around.
func sound(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) <= 4096 && utf8.ValidString(path) &&
		!strings.ContainsFunc(path, textsafe.IsUnsafeSingleLine)
}
