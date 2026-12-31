package settings_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	sections "github.com/cplieger/go/sqlitestore/settings"
)

const guide = "../../docs/configuration.md"

// told is a section as the guide's reader meets it.
type told struct {
	start func() map[string]any
	save  func(fields string) string
	whole func(value string) error // refuses a value with a field too many or too few
}

func tell[T any](r *rig, s *sections.Section[T]) told {
	fields := func(v any) map[string]any {
		b, err := json.Marshal(v)
		if err != nil {
			r.t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			r.t.Fatal(err)
		}
		return out
	}
	return told{
		start: func() map[string]any { return fields(s.Default()) },
		save: func(v string) string {
			if refused := outside[T](v); refused != "" {
				return refused
			}
			return save(r, s, v, nil)
		},
		whole: func(v string) error {
			var given map[string]any
			d := json.NewDecoder(bytes.NewReader([]byte(v)))
			d.DisallowUnknownFields()
			into := new(T)
			if err := d.Decode(into); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(v), &given); err != nil {
				return err
			}
			if got, want := slices.Sorted(maps.Keys(given)), slices.Sorted(maps.Keys(fields(s.Default()))); !slices.Equal(got, want) {
				return fmt.Errorf("it has the fields %q, the section has %q", got, want)
			}
			return nil
		},
	}
}

// outside names a number of v that the type of its field does not take, which a call
// refuses before the section sees it.
func outside[T any](v string) string {
	into := new(T)
	_ = json.Unmarshal([]byte(v), into) // a wrong value is the section's to refuse
	at := reflect.ValueOf(into).Elem()
	for i := range at.NumField() {
		if b, ok := reflect.TypeAssert[interface{ Range() (lo, hi int64) }](at.Field(i)); ok {
			if lo, hi := b.Range(); at.Field(i).Int() < lo || at.Field(i).Int() > hi {
				return at.Type().Field(i).Name + " range"
			}
		}
	}
	return ""
}

// chapter is the guide from the heading "## title" to the next one.
func chapter(t *testing.T, text, title string) string {
	t.Helper()
	_, rest, found := strings.Cut(text, "\n## "+title+"\n")
	if !found {
		t.Fatalf("the guide has no chapter %q", title)
	}
	rest, _, _ = strings.Cut(rest, "\n## ")
	return rest
}

var (
	tableRow = regexp.MustCompile("(?m)^\\| `([^`]+)` \\| (.+?) \\| (.+) \\|$")
	bounds   = regexp.MustCompile(`(?i)from ([\d,]+)( [a-z]+)? to ([\d,]+)( [a-z]+)?`)
	example  = regexp.MustCompile(`(?s)save settings/(\w+) <<(?:<'([^\n]+)'|'END'\n(.*?)\nEND)\n`)
	units    = map[string]int{"": 1, "second": 1000, "minute": 60_000, "hour": 3_600_000, "day": 86_400_000}
)

// inGuide is a start value as the guide writes it.
func inGuide(v any) string {
	if v == "" {
		return "empty"
	}
	if s, ok := v.(string); ok {
		return "`" + s + "`"
	}
	b, _ := json.Marshal(v) // from JSON
	return "`" + string(b) + "`"
}

// TestGuideSaysWhatIsTrue: the guide names every field of a section with the value it
// starts with, a number is taken up to the limits the guide gives and no further, and
// what the guide shows for copying is saved.
func TestGuideSaysWhatIsTrue(t *testing.T) {
	b, err := os.ReadFile(guide)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	r := newRig(t)
	all := map[string]told{
		"general": tell(r, r.General), "languages": tell(r, r.Languages), "search": tell(r, r.Search), "scan": tell(r, r.Scan), "timing": tell(r, r.Timing), "post_processing": tell(r, r.PostProcessing),
		"embedded_subtitles": tell(r, r.Embedded), "metadata": tell(r, r.Metadata), "backups": tell(r, r.Backups), "log": tell(r, r.Log),
	}
	sites := map[string]told{}
	for _, s := range r.Sites {
		sites[string(s.Entry.ID)] = tell(r, s.Section)
	}
	for title, section := range map[string]told{
		"General": all["general"], "Languages": all["languages"], "Search": all["search"], "Scan": all["scan"], "Timing": all["timing"], "Clean-up of subtitles": all["post_processing"],
		"Backups": all["backups"], "Log": all["log"], "Subtitle sites": sites["opensubtitles"],
	} {
		t.Run(title, func(t *testing.T) {
			start := section.start()
			named := map[string]bool{}
			for _, row := range tableRow.FindAllStringSubmatch(chapter(t, text, title), -1) {
				field, written, says := strings.TrimSuffix(row[1], "[]"), row[2], row[3]
				if written == "required" {
					continue // a field of an entry, which has no start value
				}
				at, name := start, field
				if option, ok := strings.CutPrefix(field, "options."); ok {
					at, name = start["options"].(map[string]any), option
					named["options"] = true
				}
				value, there := at[name]
				if !there {
					t.Errorf("the guide tells of %q, which the section does not have", field)
					continue
				}
				named[name] = true
				if want := inGuide(value); strings.TrimSuffix(written, " on OpenSubtitles") != want {
					t.Errorf("%s starts at %s, the guide says %s", field, want, written)
				}
				for _, l := range limits(t, field, says) {
					if got := section.save(fmt.Sprintf("{%q:%d}", field, l.value)); (got == "") != l.taken {
						t.Errorf("%s at %d is refused with %q, and the guide says %q", field, l.value, got, says)
					}
				}
			}
			for name := range start {
				if !named[name] {
					t.Errorf("the guide does not tell of %q", name)
				}
			}
		})
	}

	t.Run("formats", func(t *testing.T) {
		list := regexp.MustCompile("`([^` ]+)`").FindAllStringSubmatch(chapter(t, text, "Subtitles inside a video"), -1)
		var formats []string
		for _, m := range list[2:] { // after the names of the section and its field
			formats = append(formats, m[1])
		}
		start, _ := json.Marshal(all["embedded_subtitles"].start()["ignore_codecs"]) // from JSON
		if want := "The default is `" + strings.ReplaceAll(string(start), ",", ", ") + "`"; !strings.Contains(text, want) {
			t.Errorf("the guide does not say %q", want)
		}
		value, _ := json.Marshal(map[string][]string{"ignore_codecs": append([]string{"pgs", "vobsub"}, formats...)}) // text
		if got := all["embedded_subtitles"].save(string(value)); got != "" || len(formats) != 9 {
			t.Errorf("the formats of the guide, %q, are refused with %q", formats, got)
		}
	})

	t.Run("sites", func(t *testing.T) {
		var names []string
		for _, row := range regexp.MustCompile("(?m)^\\| [^`|]+ \\| `(\\w+)` \\|").FindAllStringSubmatch(chapter(t, text, "Subtitle sites"), -1) {
			names = append(names, row[1])
		}
		if want := slices.Sorted(maps.Keys(sites)); !slices.Equal(slices.Sorted(slices.Values(names)), want) {
			t.Errorf("the guide lists %q, there are %q", names, want)
		}
	})

	t.Run("examples", func(t *testing.T) {
		shown := example.FindAllStringSubmatch(text, -1)
		if len(shown) < 2 {
			t.Fatalf("the guide shows %d saves", len(shown))
		}
		for _, m := range shown {
			var sent struct{ Value json.RawMessage }
			section, known := all[m[1]]
			if err := json.Unmarshal([]byte(m[2]+m[3]), &sent); err != nil || !known {
				t.Errorf("the example for %q cannot be sent: %v", m[1], err)
				continue
			}
			if err := section.whole(string(sent.Value)); err != nil {
				t.Errorf("the example for %s: %v", m[1], err)
			}
			if refused := section.save(string(sent.Value)); refused != "" {
				t.Errorf("the example for %s is refused: %s", m[1], refused)
			}
		}
	})
}

type limit struct {
	value int
	taken bool
}

// limits are the values at and beside the ends that says gives for field, none where it
// gives none.
func limits(t *testing.T, field, says string) []limit {
	t.Helper()
	m := bounds.FindStringSubmatch(says)
	if m == nil {
		return nil
	}
	end := func(number, unit string) int {
		n, err := strconv.Atoi(strings.ReplaceAll(number, ",", ""))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(field, "_ms") {
			return n
		}
		times, known := units[strings.TrimSuffix(strings.TrimSpace(unit), "s")]
		if !known {
			t.Fatalf("%s: no unit of time in %q", field, says)
		}
		return n * times
	}
	low, high := end(m[1], m[2]), end(m[3], m[4])
	return []limit{{low - 1, false}, {low, true}, {high, true}, {high + 1, false}}
}
