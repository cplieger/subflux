package language

import (
	"strings"
	"testing"
)

func TestFromName(t *testing.T) {
	for name, want := range map[string]string{
		"Tagalog":                 "fil",
		"Bangla":                  "bn",
		"Portuguese (Brazil)":     "pt-BR",
		"portuguese (brazil)":     "pt-BR",
		"Chinese (Traditional)":   "zh-Hant",
		"Norwegian":               "no",
		"Norwegian Bokmål":        "nb",
		"Serbo-Croatian":          "sr-Latn",
		"  French  ":              "fr",
		"FRENCH":                  "fr",
		"fre":                     "fr",
		"ger":                     "de",
		"eng":                     "en",
		"pt-BR":                   "pt-BR",
		"Chinese":                 "zh",
		"Serbian":                 "sr",
		"Spanish (Latin America)": "es-419",
		"Any":                     "any",
	} {
		if got, ok := FromName(name); !ok || got.String() != want {
			t.Errorf("FromName(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"", "   ", "und", "lang=a:b", "Klingonese", "Flemish", "Spanish (Latino)", "Bengali", strings.Repeat("a", 65), " " + strings.Repeat("x", 64) + " "} {
		if got, ok := FromName(name); ok || got != (Tag{}) {
			t.Errorf("FromName(%q) = %q, %v; want false", name, got, ok)
		}
	}
	overLong := "en-x-aaaaaaaa-bbbbbbbb-cccccccc-dddddddd-eeeeeeee-ffffffff-gggggggg"
	if _, ok := Parse(overLong); !ok || len(overLong) <= 64 {
		t.Fatalf("the bound fixture %q (%d bytes) must parse and exceed 64 bytes", overLong, len(overLong))
	}
	if got, ok := FromName(overLong); ok {
		t.Errorf("FromName of a %d-byte tag = %q, true; want false past the 64-byte bound", len(overLong), got)
	}
	if got, ok := FromName("\u00a0Tagalog\u2003"); !ok || got.String() != "fil" {
		t.Errorf("FromName of Tagalog between Unicode spaces = %q, %v; want fil", got, ok)
	}
	atBound := "en-x-aaaaaaaa-bbbbbbbb-cccccccc-dddddddd-eeeeeeee-ffffffff-ggggg"
	if want, ok := Parse(atBound); !ok || len(atBound) != 64 {
		t.Fatalf("the bound fixture %q (%d bytes) must parse and be 64 bytes", atBound, len(atBound))
	} else if got, ok := FromName(atBound); !ok || got != want {
		t.Errorf("FromName of a 64-byte tag = %q, %v; want %q: the bound admits 64 bytes", got, ok, want)
	}
	if got, ok := FromName(" en" + strings.Repeat(" ", 70)); !ok || got.String() != "en" {
		t.Errorf("FromName of en with trailing spaces = %q, %v; want en: the bound applies after trimming", got, ok)
	}
}

// TestEveryNameHasOneTag: 195 names at CLDR 48, and no two tags share one.
func TestEveryNameHasOneTag(t *testing.T) {
	if tags, names := len(namedTags()), len(composedNames()); tags != 195 || names != tags {
		t.Errorf("%d names for %d tags, want 195 for 195", names, tags)
	}
}
