package arr

import (
	"testing"

	"github.com/cplieger/subflux/internal/language"
)

func FuzzLanguageName(f *testing.F) {
	for _, r := range arrNames(f) {
		f.Add(r.name)
	}
	for name := range otherEnglishNames {
		f.Add(name)
	}
	f.Fuzz(func(t *testing.T, name string) {
		tag, ok := languageName(name)
		if !ok {
			if tag != (language.Tag{}) {
				t.Fatalf("languageName(%q) refused with a non-zero tag %q", name, tag)
			}
			return
		}
		if tag == (language.Tag{}) {
			t.Fatalf("languageName(%q) answered the zero tag and true", name)
		}
		if again, ok := language.Parse(tag.String()); !ok || again != tag {
			t.Fatalf("languageName(%q) = %q; Parse of its text = %q, %v", name, tag, again, ok)
		}
	})
}
