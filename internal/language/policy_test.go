package language

import (
	"slices"
	"strings"
	"testing"
)

func tagsOf(ts []Target) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Tag.String()
	}
	return out
}

func tags(t *testing.T, raws ...string) []Tag {
	t.Helper()
	out := make([]Tag, len(raws))
	for i, r := range raws {
		out[i] = mustParse(t, r)
	}
	return out
}

// aPolicy is for the given languages.
func aPolicy(s Settings) Policy { return NewPolicy(&s) }

// rule answers audio with targets, wanted's text.
func rule(t *testing.T, audio string, targets ...string) Rule {
	t.Helper()
	return Rule{Audio: mustParse(t, audio), Targets: wanted(t, targets...)}
}

// wanted reads "en" or "en:hi,forced".
func wanted(t *testing.T, langs ...string) []Wanted {
	t.Helper()
	out := make([]Wanted, len(langs))
	for i, l := range langs {
		tag, variants, _ := strings.Cut(l, ":")
		out[i] = Wanted{Tag: mustParse(t, tag), Variants: []Variant{Standard}, HICounts: true}
		if variants == "" {
			continue
		}
		out[i].Variants = nil
		for v := range strings.SplitSeq(variants, ",") {
			out[i].Variants = append(out[i].Variants, map[string]Variant{"standard": Standard, "hi": HI, "forced": Forced}[v])
		}
	}
	return out
}

func chain(t *testing.T) Policy {
	t.Helper()
	return aPolicy(Settings{Default: wanted(t, "en"), Rules: []Rule{
		rule(t, "ja", "en:hi"), rule(t, "es"), rule(t, "pt", "pt"), rule(t, "pt-BR", "pt-BR"), rule(t, "fr", "fr"), rule(t, "fr-CA", "fr-CA"), rule(t, "nb", "nb"),
	}})
}

func aSettings(t *testing.T) Settings {
	t.Helper()
	return Settings{CloseVarieties: true, Default: wanted(t, "pt-BR:standard,forced", "en"), Tagged: []TagRule{{Label: "Kids", Targets: wanted(t, "pt-BR")}}, Rules: []Rule{rule(t, "ja", "en:hi"), rule(t, "es")}}
}

func TestTargetsForSkipRule(t *testing.T) {
	p := chain(t)
	t.Run("on the original language", func(t *testing.T) {
		if got, _ := p.TargetsFor(nil, mustParse(t, "es"), tags(t, "ja")); len(got) != 0 {
			t.Errorf("TargetsFor = %v; want nothing", tagsOf(got))
		}
	})
	t.Run("on the second audio track", func(t *testing.T) {
		if got, _ := p.TargetsFor(nil, mustParse(t, "ko"), tags(t, "ko", "es", "ja")); len(got) != 0 {
			t.Errorf("TargetsFor = %v; want nothing", tagsOf(got))
		}
	})
}

func TestTargetsFor(t *testing.T) {
	p := chain(t)
	for _, r := range []struct {
		name     string
		original string
		audio    []string
		want     []string
		variants []Variant
	}{
		{"original match", "ja", []string{"es"}, []string{"en"}, []Variant{HI}},
		{"audio fallback", "ko", []string{"ko", "ja"}, []string{"en"}, []Variant{HI}},
		{"defaults", "ko", []string{"ko"}, []string{"en"}, []Variant{Standard}},
		{"zero original and no audio", "", nil, []string{"en"}, []Variant{Standard}},
		{"zero audio tracks", "", []string{"", ""}, []string{"en"}, []Variant{Standard}},
		{"closest tier: pt-BR audio picks the pt-BR rule", "pt-BR", nil, []string{"pt-BR"}, []Variant{Standard}},
		{"closest tier: pt-PT audio", "pt-PT", nil, []string{"pt"}, []Variant{Standard}},
		{"tie by config order: fr-BE matches fr and fr-CA alike", "fr-BE", nil, []string{"fr"}, []Variant{Standard}},
		{"exact fr-CA wins over fr", "fr-CA", nil, []string{"fr-CA"}, []Variant{Standard}},
		{"cross-language tier is no audio match", "nn", []string{"nn"}, []string{"en"}, []Variant{Standard}},
	} {
		t.Run(r.name, func(t *testing.T) {
			var original Tag
			if r.original != "" {
				original = mustParse(t, r.original)
			}
			audio := make([]Tag, len(r.audio))
			for i, a := range r.audio {
				if a != "" {
					audio[i] = mustParse(t, a)
				}
			}
			got, _ := p.TargetsFor(nil, original, audio)
			if !slices.Equal(tagsOf(got), r.want) || len(got) != 1 || !slices.Equal(got[0].Variants, r.variants) {
				t.Errorf("TargetsFor = %v %v; want %v %v", tagsOf(got), got, r.want, r.variants)
			}
		})
	}
	t.Run("zero Policy", func(t *testing.T) {
		if got, _ := (Policy{}).TargetsFor(nil, mustParse(t, "en"), nil); len(got) != 0 {
			t.Errorf("TargetsFor = %v; want nothing", got)
		}
	})
}

// TestWhatDecides: a tag comes before the spoken language and that before the default,
// and the first of two rules for tags wins.
func TestWhatDecides(t *testing.T) {
	p := aPolicy(Settings{
		Default: wanted(t, "en"), Rules: []Rule{rule(t, "ja", "de")},
		Tagged: []TagRule{{Label: " Kids ", Targets: wanted(t, "fr")}, {Label: "mute"}, {Label: "anime", Targets: wanted(t, "es")}},
	})
	for _, c := range []struct {
		name   string
		labels []string
		spoken string
		want   []string
		by     WantedBy
	}{
		{"no tag", nil, "ko", []string{"en"}, WantedByDefault},
		{"a tag nobody has a rule for", []string{"4k"}, "ja", []string{"de"}, wantedByAudio},
		{"a tag before the spoken language", []string{"4k", "kids"}, "ja", []string{"fr"}, WantedByTag},
		{"the first of two rules", []string{"anime", "kids"}, "ko", []string{"fr"}, WantedByTag},
		{"a tag that asks for nothing", []string{"mute"}, "ja", nil, WantedByTag},
	} {
		got, by := p.TargetsFor(c.labels, mustParse(t, c.spoken), nil)
		if !slices.Equal(tagsOf(got), c.want) || by != c.by {
			t.Errorf("%s: %v by %v, want %v by %v", c.name, tagsOf(got), by, c.want, c.by)
		}
	}
}

func TestTargetsUnion(t *testing.T) {
	p := aPolicy(Settings{Default: wanted(t, "pt-BR:forced", "en"), Tagged: []TagRule{{Label: "kids", Targets: wanted(t, "fr")}}, Rules: []Rule{rule(t, "ja", "en:hi,standard", "ja"), rule(t, "ko", "pt-BR:standard")}})
	got := p.Targets()
	if want := []string{"pt-BR", "en", "fr", "ja"}; !slices.Equal(tagsOf(got), want) {
		t.Fatalf("Targets() = %v; want %v", tagsOf(got), want)
	}
	for i, want := range [][]Variant{{Standard, Forced}, {Standard, HI}, {Standard}, {Standard}} {
		if !slices.Equal(got[i].Variants, want) {
			t.Errorf("%s variants = %v; want %v", got[i].Tag, got[i].Variants, want)
		}
	}
	if len((Policy{}).Targets()) != 0 {
		t.Error("the zero Policy has targets")
	}
}

func TestTargetsForReturnsCopy(t *testing.T) {
	p := aPolicy(aSettings(t))
	for name, get := range map[string]func() []Target{
		"TargetsFor": func() []Target { got, _ := p.TargetsFor(nil, Tag{}, nil); return got },
		"for a tag":  func() []Target { got, _ := p.TargetsFor([]string{"kids"}, Tag{}, nil); return got },
		"Targets":    p.Targets,
	} {
		t.Run(name, func(t *testing.T) {
			first := get()
			first[0].Tag = mustParse(t, "de")
			first[0].Variants[0] = HI
			again := get()
			if again[0].Tag.String() != "pt-BR" || again[0].Variants[0] != Standard {
				t.Errorf("a mutated answer changed a later one: %v", again[0])
			}
		})
	}
}

func TestDigest(t *testing.T) {
	base := aPolicy(aSettings(t)).Digest()
	if aPolicy(aSettings(t)).Digest() != base {
		t.Error("equal settings have two digests")
	}
	for name, change := range map[string]func(*Settings){
		"switch":         func(s *Settings) { s.CloseVarieties = false },
		"tag":            func(s *Settings) { s.Default[0].Tag = mustParse(t, "pt-PT") },
		"variant":        func(s *Settings) { s.Default[0].Variants[1] = HI },
		"hi counts":      func(s *Settings) { s.Default[1].HICounts = false },
		"variant order":  func(s *Settings) { slices.Reverse(s.Default[0].Variants) },
		"label":          func(s *Settings) { s.Tagged[0].Label = "children" },
		"tag targets":    func(s *Settings) { s.Tagged[0].Targets = nil },
		"audio":          func(s *Settings) { s.Rules[0].Audio = mustParse(t, "ko") },
		"rule targets":   func(s *Settings) { s.Rules[1].Targets = wanted(t, "es") },
		"default order":  func(s *Settings) { slices.Reverse(s.Default) },
		"a target moved": func(s *Settings) { s.Default = s.Default[:1] },
	} {
		t.Run(name, func(t *testing.T) {
			s := aSettings(t)
			if change(&s); aPolicy(s).Digest() == base {
				t.Error("the change left the digest")
			}
		})
	}
	t.Run("zero Policy", func(t *testing.T) {
		if (Policy{}).Digest() != zeroDigest || zeroDigest == ([32]byte{}) || zeroDigest == base {
			t.Errorf("zero Policy digest %x", (Policy{}).Digest())
		}
	})
}

func TestHICounts(t *testing.T) {
	for text, want := range map[string]bool{"en": true, "en:standard,hi": false, "en:standard,forced": true} {
		for _, asked := range []bool{true, false} {
			s := Settings{Default: wanted(t, text)}
			s.Default[0].HICounts = asked
			p := aPolicy(s)
			mine, _ := p.TargetsFor(nil, Tag{}, nil)
			for _, got := range [][]Target{mine, p.Targets()} {
				if len(got) != 1 || got[0].HICounts() != (want && asked) {
					t.Errorf("%s, asked %v: targets %+v, want HICounts %v", text, asked, got, want && asked)
				}
			}
		}
	}
}

// A wanted language has to be readable from the name of its file, and the
// Mandarin that is spoken names no script, so it matches a rule alone.
func TestNameable(t *testing.T) {
	for _, tag := range append(slices.Clone(collidingTags), "zh") {
		if mustParse(t, tag).nameable() {
			t.Errorf("%s can be wanted", tag)
		}
	}
	for _, tag := range []string{"en", "pt-BR", "zh-Hant", "es-419", "ku-Arab-IQ"} {
		if !mustParse(t, tag).nameable() {
			t.Errorf("%s cannot be wanted", tag)
		}
	}
	p := aPolicy(Settings{Rules: []Rule{rule(t, "zh", "zh-Hant")}})
	if got, _ := p.TargetsFor(nil, mustParse(t, "cmn"), nil); len(got) != 1 || got[0].Tag.String() != "zh-Hant" {
		t.Errorf("TargetsFor(cmn) = %v; want zh-Hant", got)
	}
}
