// Package languagetest makes language policies for tests.
package languagetest

import (
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
)

// NoHI is what takes subtitles for the deaf out of a language.
const NoHI = "nohi"

// Close is what turns the close varieties on among Policy's languages.
const Close = "close"

// Policy wants langs for every video, each one a tag with the variants after
// a colon, "en" or "en:standard,hi", the standard one when none is named. With
// NoHI among them no subtitle for the deaf counts.
func Policy(t testing.TB, langs ...string) language.Policy {
	t.Helper()
	s := language.Settings{}
	for _, l := range langs {
		if l == Close {
			s.CloseVarieties = true
			continue
		}
		s.Default = append(s.Default, wanted(t, l))
	}
	return language.NewPolicy(&s)
}

func wanted(t testing.TB, text string) language.Wanted {
	t.Helper()
	name, variants, found := strings.Cut(text, ":")
	if !found {
		variants = "standard"
	}
	tag, ok := language.Parse(name)
	if !ok || tag.String() != name {
		t.Fatalf("languagetest: %q is no canonical language tag", name)
	}
	w := language.Wanted{Tag: tag, HICounts: true}
	for v := range strings.SplitSeq(variants, ",") {
		if v == NoHI {
			w.HICounts = false
			continue
		}
		var one language.Variant
		if err := one.UnmarshalText([]byte(v)); err != nil {
			t.Fatalf("languagetest: %q: %v", text, err)
		}
		w.Variants = append(w.Variants, one)
	}
	return w
}
