package arr

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
)

type arrName struct{ name, want string }

func arrNames(t testing.TB) []arrName {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "arr-languages.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []arrName
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, want, ok := strings.Cut(line, "\t")
		if !ok || name == "" || want == "" {
			t.Fatalf("arr-languages.txt line %q is not name<TAB>tag", line)
		}
		out = append(out, arrName{name, want})
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLanguageNameArrNames(t *testing.T) {
	rows := arrNames(t)
	if len(rows) != 64 {
		t.Fatalf("arr-languages.txt holds %d names, want the recorded 64", len(rows))
	}
	for i, r := range rows {
		if i > 0 && rows[i-1].name >= r.name {
			t.Errorf("arr-languages.txt: %q follows %q; want sorted, unique names", r.name, rows[i-1].name)
		}
		got, ok := languageName(r.name)
		switch {
		case r.want == "-" && (ok || got != language.Tag{}):
			t.Errorf("languageName(%q) = %q, %v; want false", r.name, got, ok)
		case r.want != "-" && (!ok || got.String() != r.want):
			t.Errorf("languageName(%q) = %q, %v; want %s", r.name, got, ok, r.want)
		}
	}
}

func TestLanguageName(t *testing.T) {
	for name, want := range map[string]string{
		"Tagalog":                 "fil",
		"Spanish (Latino)":        "es-419",
		" spanish (LATINO) ":      "es-419",
		"Flemish":                 "nl-BE",
		"Bengali":                 "bn",
		"Bangla":                  "bn",
		"Portuguese (Brazil)":     "pt-BR",
		"Norwegian Bokmål":        "nb",
		"  French  ":              "fr",
		"FRENCH":                  "fr",
		"fre":                     "fr",
		"ger":                     "de",
		"eng":                     "en",
		"pt-BR":                   "pt-BR",
		"Spanish (Latin America)": "es-419",
	} {
		if got, ok := languageName(name); !ok || got.String() != want {
			t.Errorf("languageName(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "   ", "Unknown", "any", "ORIGINAL", " Any ", "und", "Klingonese", strings.Repeat("a", 65)} {
		if got, ok := languageName(name); ok || got != (language.Tag{}) {
			t.Errorf("languageName(%q) = %q, %v; want false", name, got, ok)
		}
	}
}
