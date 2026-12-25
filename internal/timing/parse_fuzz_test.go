package timing_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/timing"
)

// FuzzParseCues: every accepted document is held in at most twice its length,
// and what is held reads as the same format and events and as itself.
func FuzzParseCues(f *testing.F) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.*"))
	if err != nil {
		f.Fatal(err)
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("[Script Info]\n[Events]\nFormat: Start, End, Text\nDialogue: 0:00:01.00,0:00:02.00,a\n"))
	f.Add([]byte("WEBVTT\n\n00:01.000 --> 00:02.000\n<i.x>a</i> &amp;\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := timing.ParseCues(b)
		if err != nil {
			return
		}
		if n := len(c.Doc()); n > 2*len(b) {
			t.Fatalf("a document of %d bytes for %d input bytes", n, len(b))
		}
		got, err := timing.Reparse(c)
		if err != nil {
			t.Fatalf("Reparse(ParseCues(%q)): %v", b, err)
		}
		if got.Format() != c.Format() || !slices.Equal(got.Events(), c.Events()) {
			t.Fatalf("read again %v %+v, parsed %v %+v", got.Format(), got.Events(), c.Format(), c.Events())
		}
		if !bytes.Equal(got.Doc(), c.Doc()) {
			t.Fatalf("the document read again is %q, want %q", got.Doc(), c.Doc())
		}
	})
}
