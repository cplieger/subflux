package language

import (
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/core/errcode"
)

func TestTagRulesRefused(t *testing.T) {
	kids := TagRule{Label: "kids", Targets: wanted(t, "fr")}
	for _, c := range []struct {
		name   string
		tagged []TagRule
		want   []string
	}{
		{"a rule and one that asks for nothing", []TagRule{kids, {Label: "mute"}}, nil},
		{"no label", []TagRule{{Label: " ", Targets: wanted(t, "fr")}}, []string{"tagged[0].label malformed"}},
		{"a label too long", []TagRule{{Label: strings.Repeat("a", MaxLabel+1)}}, []string{"tagged[0].label malformed"}},
		{"the same label in another case", []TagRule{kids, {Label: "Kids "}}, []string{"tagged[1].label duplicate"}},
		{"a language twice", []TagRule{{Label: "kids", Targets: wanted(t, "fr", "fr")}}, []string{"tagged[0].targets[1].tag duplicate"}},
		{"too many", slices.Repeat([]TagRule{kids}, maxRules+1), []string{"tagged range"}},
	} {
		var f ownFindings
		checkSettings(&f, Settings{Tagged: c.tagged})
		var got []string
		for _, one := range errcode.FieldErrors(f) {
			got = append(got, one.Path+" "+strings.TrimPrefix(string(one.Code), "field_"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
