package subtitlefile_test

import (
	"testing"
	"unicode/utf8"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/subtitlefile"
	"golang.org/x/text/unicode/norm"
)

// FuzzOwner_spelling: a video owns its subtitle, and the subtitle's tail is
// read, whichever of Unicode's two forms each name is spelled in.
func FuzzOwner_spelling(f *testing.F) {
	for _, s := range []string{"Am\u00e9lie", "Ame\u0301lie", "Movie", "\u00c9te\u0301.2003", "\u1ec7", "\ud55c\uad6d", "\u212b", "a\xff\u0301"} {
		f.Add(s)
	}
	english, ok := language.Parse("en")
	if !ok {
		f.Fatal("en does not parse")
	}
	f.Fuzz(func(t *testing.T, stem string) {
		pairs := [][2]string{{stem, stem}}
		if utf8.ValidString(stem) { // no other text has two forms
			one, two := norm.NFC.String(stem), norm.NFD.String(stem)
			pairs = append(pairs, [][2]string{{one, two}, {two, one}, {stem, one}, {stem, two}}...)
		}
		for _, p := range pairs {
			video, name := p[0], p[1]+".en.srt"
			if owner, ok := subtitlefile.Owner([]string{video}, name); !ok || owner != video {
				t.Fatalf("Owner([%+q], %+q) = %+q, %v; want the video", video, name, owner, ok)
			}
			want := subtitlefile.Name{Tag: english, Ext: subtitlefile.ExtSRT}
			if got, ok := subtitlefile.Parse(video, name); !ok || got != want {
				t.Fatalf("Parse(%+q, %+q) = %+v, %v; want %+v", video, name, got, ok, want)
			}
		}
	})
}
