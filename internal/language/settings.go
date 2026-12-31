package language

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
)

// The limits bound the planner's loops, far above any real configuration.
const (
	maxListTargets  = 16
	maxRules        = 64
	maxDistinctTags = 32
)

const (
	fieldDefault = "default"
	fieldRules   = "rules"
	fieldTagged  = "tagged"
)

// MaxLabel is how long the label of a tag can be, in bytes.
const MaxLabel = 64

// Label is how labels of tags are compared: trimmed and in lower case.
func Label(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Settings are the subtitle languages a person wants. For a title the first of Tagged
// that fits decides, then the closest of Rules, then Default.
type Settings struct {
	// Default is what a video wants that no rule matches.
	Default []Wanted  `json:"default"`
	Tagged  []TagRule `json:"tagged"`
	Rules   []Rule    `json:"rules"`
	// CloseVarieties lets a close variety, such as en-GB for en-US, stand in.
	CloseVarieties bool `json:"close_varieties"`
}

// Wanted is one subtitle language with the variants wanted in it.
type Wanted struct {
	Tag      Tag       `json:"tag"`
	Variants []Variant `json:"variants"`
	// HICounts takes a subtitle for the deaf for one in the language.
	HICounts bool `json:"hi_counts"`
}

// Rule is what a video wants whose original or audio language is Audio; with
// no targets it wants nothing.
type Rule struct {
	Audio   Tag      `json:"audio"`
	Targets []Wanted `json:"targets"`
}

// TagRule is what the videos of a title want that has a tag with Label in Sonarr or
// Radarr; with no targets they want nothing.
type TagRule struct {
	Label   string   `json:"label"`
	Targets []Wanted `json:"targets"`
}

// NewSection is the section of the subtitle languages, with none wanted until
// somebody names one.
func NewSection() *settings.Section[Settings] {
	return &settings.Section[Settings]{
		Name:    "languages",
		Default: func() Settings { return Settings{Default: []Wanted{}, Tagged: []TagRule{}, Rules: []Rule{}} },
		Check:   checkSettings,
	}
}

func checkSettings(f settings.Findings, v Settings) {
	distinct := map[Tag]bool{}
	checkWanted(f, fieldDefault, fieldDefault, v.Default, distinct)
	if len(v.Tagged) > maxRules {
		f.RefuseRange(fieldTagged, atMost(maxRules), fieldTagged)
		return
	}
	for i := range v.Tagged {
		r, path := &v.Tagged[i], fmt.Sprintf("%s[%d]", fieldTagged, i)
		switch label := Label(r.Label); {
		case label == "" || len(label) > MaxLabel:
			f.Refuse(path+".label", errcode.FieldMalformed, fieldTagged)
		case slices.ContainsFunc(v.Tagged[:i], func(o TagRule) bool { return Label(o.Label) == label }):
			f.Refuse(path+".label", errcode.FieldDuplicate, fieldTagged)
		}
		checkWanted(f, path+".targets", fieldTagged, r.Targets, distinct)
	}
	if len(v.Rules) > maxRules {
		f.RefuseRange(fieldRules, atMost(maxRules), fieldRules)
		return
	}
	for i := range v.Rules {
		r, path := &v.Rules[i], fmt.Sprintf("%s[%d]", fieldRules, i)
		switch {
		case r.Audio == (Tag{}):
			f.Refuse(path+".audio", errcode.FieldRequired, fieldRules)
		case slices.ContainsFunc(v.Rules[:i], func(o Rule) bool { return o.Audio == r.Audio }):
			f.Refuse(path+".audio", errcode.FieldDuplicate, fieldRules)
		}
		checkWanted(f, path+".targets", fieldRules, r.Targets, distinct)
	}
	if len(distinct) > maxDistinctTags {
		f.RefuseRange(fieldRules, atMost(maxDistinctTags), fieldRules, fieldTagged, fieldDefault)
	}
}

// checkWanted checks the list at path, a part of field, and adds its tags to
// distinct.
func checkWanted(f settings.Findings, path, field string, list []Wanted, distinct map[Tag]bool) {
	if len(list) > maxListTargets {
		f.RefuseRange(path, atMost(maxListTargets), field)
		return
	}
	for i := range list {
		w, at := &list[i], fmt.Sprintf("%s[%d]", path, i)
		switch {
		case w.Tag == (Tag{}):
			f.Refuse(at+".tag", errcode.FieldRequired, field)
		case !w.Tag.nameable():
			f.Refuse(at+".tag", errcode.FieldEnum, field)
		case slices.ContainsFunc(list[:i], func(o Wanted) bool { return o.Tag == w.Tag }):
			f.Refuse(at+".tag", errcode.FieldDuplicate, field)
		}
		distinct[w.Tag] = true
		if len(w.Variants) == 0 {
			f.Refuse(at+".variants", errcode.FieldRequired, field)
		}
		for j, v := range w.Variants {
			switch {
			case v < Standard || v > Forced:
				f.Refuse(fmt.Sprintf("%s.variants[%d]", at, j), errcode.FieldEnum, field)
			case slices.Contains(w.Variants[:j], v):
				f.Refuse(fmt.Sprintf("%s.variants[%d]", at, j), errcode.FieldDuplicate, field)
			}
		}
	}
}

func atMost(n int64) errcode.Range { return errcode.Range{Max: new(n), Of: errcode.RangeItems} }

// nameable reports whether a subtitle file can carry t in its name and be read
// back as t: bare zh names no script, and cht means another language there.
func (t Tag) nameable() bool {
	_, collides := readExceptions[asciiLower(t.String())]
	return !collides && t.String() != chineseLanguage
}

// NewPolicy is s in force.
func NewPolicy(s *Settings) Policy {
	p := &policy{closeVarieties: s.CloseVarieties, defaults: TargetsOf(s.Default)}
	for _, r := range s.Tagged {
		p.tagged = append(p.tagged, tagRule{label: Label(r.Label), targets: TargetsOf(r.Targets)})
	}
	for _, r := range s.Rules {
		p.rules = append(p.rules, audioRule{audio: r.Audio, targets: TargetsOf(r.Targets)})
	}
	p.targets = unionTargets(p)
	p.digest = digestOf(p)
	return Policy{p}
}

// TargetsOf is list as a policy has it.
func TargetsOf(list []Wanted) []Target {
	out := make([]Target, len(list))
	for i, w := range list {
		out[i] = Target{Tag: w.Tag, Variants: slices.Clone(w.Variants), NoHI: !w.HICounts}
	}
	return out
}

// CheckOwn is what is wrong with list as the languages of one title, at path. An empty
// list asks for no subtitle at all, so a nil one, which is JSON's null, is refused.
func CheckOwn(path string, list []Wanted) errcode.FieldErrors {
	var f ownFindings
	if list == nil {
		f.Refuse(path, errcode.FieldRequired)
	}
	checkWanted(&f, path, path, list, map[Tag]bool{})
	return errcode.FieldErrors(f)
}

// ownFindings are the findings against a value that has none before it to rest on.
type ownFindings errcode.FieldErrors

func (f *ownFindings) Refuse(path string, code errcode.Code, _ ...string) {
	*f = append(*f, errcode.Field{Path: path, Code: code})
}

func (f *ownFindings) RefuseRange(path string, limits errcode.Range, _ ...string) {
	*f = append(*f, errcode.Field{Path: path, Code: errcode.FieldRange, Range: &limits})
}
