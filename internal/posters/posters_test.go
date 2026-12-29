package posters

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cplieger/subflux/internal/mediasource"
)

// TestFolder: the folder is made for subflux alone, and no link leads its pictures
// somewhere else.
func TestFolder(t *testing.T) {
	none := func() *mediasource.Set { return nil }
	dir := filepath.Join(t.TempDir(), "posters")
	p, err := Open(dir, none)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder: %v, %v; want mode 0700", info, err)
	}
	link := filepath.Join(t.TempDir(), "posters")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if p, err := Open(link, none); err == nil {
		_ = p.Close(context.Background())
		t.Error("a link was taken for the folder")
	}
}
