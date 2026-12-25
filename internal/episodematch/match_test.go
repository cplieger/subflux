package episodematch

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
)

// firefly is the season as it was first shown. Its discs number it otherwise,
// with Serenity first.
func firefly() Series {
	out := Series{{Title: "Behind the Scenes", Season: 0, Number: 1, Shown: true}}
	for i, title := range []string{"The Train Job", "Bushwhacked", "Our Mrs. Reynolds", "Jaynestown", "Out of Gas", "Shindig", "Safe", "Ariel", "War Stories", "Objects in Space", "Serenity"} {
		out = append(out, Episode{Title: title, Season: 1, Number: i + 1, Absolute: i + 1, Shown: true})
	}
	return append(out, Episode{Title: "Trash", Season: 2, Number: 1})
}

func TestReadOneName(t *testing.T) {
	s := firefly()
	for _, c := range []struct {
		name    string
		episode int
		want    Reading
	}{
		{"Firefly.S01E02.720p.BluRay.x264-GRP", 2, Reading{Numbered: true}},
		{"Firefly.S01E02.720p.BluRay.x264-GRP", 3, Reading{Refuted: true}},
		{"Firefly.S01E02-E03.720p.BluRay.x264-GRP", 3, Reading{Numbered: true}},
		{"Firefly - 1x02 - Bushwhacked.srt", 2, Reading{Titled: true, Numbered: true}},
		{"Firefly - 1x03 - Bushwhacked.srt", 2, Reading{Titled: true}},
		{"Firefly - 1x03 - Bushwhacked.srt", 3, Reading{Refuted: true, Numbered: true}},
		{"Firefly.720p.BluRay.x264-GRP", 2, Reading{}},
		{"[Group] Firefly - 07 [1080p].ass", 7, Reading{Numbered: true}},
		{"[Group] Firefly - 07 [1080p].ass", 8, Reading{Refuted: true}},
		{"[Group] Firefly - 01 [1080p].ass", 12, Reading{}}, // the first of all, or of the second season
	} {
		if got := s.Read(c.episode, c.name); got != c.want {
			t.Errorf("%s for episode %d: %+v, want %+v", c.name, c.episode, got, c.want)
		}
	}
}

func pack(names ...string) []Member {
	out := make([]Member, len(names))
	for i, n := range names {
		out[i] = Member{Name: n, Flags: language.Flags{HI: strings.Contains(n, ".sdh.")}}
	}
	return out
}

func season(n int) (names []string) {
	for i := range n {
		names = append(names, fmt.Sprintf("Season 1/Firefly.S01E%02d.720p.srt", i+1))
	}
	return names
}

func TestPickFromASeason(t *testing.T) {
	s := firefly()
	discs := []string{"Firefly 1x01 - Serenity.srt", "Firefly 1x02 - The Train Job.srt", "Firefly 1x03 - Bushwhacked.srt", "Firefly 1x04.srt"}
	for _, c := range []struct {
		name    string
		members []Member
		episode int
		v       language.Variant
		person  bool
		want    Choice
	}{
		{"by its number", pack(season(11)...), 4, language.Standard, false, Choice{Member: 3, ByNumber: true}},
		{"by its title, whatever its number", pack(discs...), 2, language.Standard, false, Choice{Member: 2}},
		{"a number of another order", pack(discs...), 4, language.Standard, false, Choice{Member: -1, Refusal: OtherOrder}},
		{"which a person may take", pack(discs...), 4, language.Standard, true, Choice{Member: 3, ByNumber: true}},
		{"more than were shown", pack(season(14)...), 4, language.Standard, false, Choice{Member: -1, Refusal: OtherOrder}},
		{"others than were shown", pack(append(season(10), "Firefly.S01E12.srt")...), 4, language.Standard, false, Choice{Member: -1, Refusal: OtherOrder}},
		{"a file for two is not for one", pack(append(season(11)[2:], "Firefly.S01E01E02.srt")...), 1, language.Standard, false, Choice{Member: -1, Refusal: NoMember}},
		{"two of each count once", pack(append(season(11), "Firefly.S01E04.sdh.srt")...), 4, language.HI, false, Choice{Member: 11, ByNumber: true}},
		{"none of that kind", pack(season(11)...), 4, language.HI, false, Choice{Member: -1, Refusal: NoMember}},
		{"a special has no number to go by", pack("Firefly.S00E01.srt"), 0, language.Standard, true, Choice{Member: -1, Refusal: NoMember}},
		{"but a title", pack("Firefly.S00E07.Behind.the.Scenes.srt", "x.srt"), 0, language.Standard, false, Choice{Member: 0}},
	} {
		if got := s.Pick(c.episode, c.members, c.v, c.person); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Bare numbers count under the season that was asked for.
func TestPickByBareNumbers(t *testing.T) {
	var names []string
	for i := range 11 {
		names = append(names, fmt.Sprintf("%02d.srt", i+1))
	}
	slices.Reverse(names)
	if got := firefly().Pick(4, pack(names...), language.Standard, false); got != (Choice{Member: 7, ByNumber: true}) {
		t.Errorf("%+v", got)
	}
}

// The folder says the season where the name does not.
func TestPickFromTwoSeasons(t *testing.T) {
	s := append(firefly()[:12:12], Episode{Title: "Trash", Season: 2, Number: 1, Shown: true})
	members := pack("Season 1/01.srt", "Season 1/02.srt", "Season 2/01.srt")
	if got := s.Pick(12, members, language.Standard, false); got != (Choice{Member: 2, ByNumber: true}) {
		t.Errorf("%+v", got)
	}
}
