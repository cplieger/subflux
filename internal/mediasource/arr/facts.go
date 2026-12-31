package arr

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// IMDb reads "tt" followed by decimal digits; anything else, or a number
// media.ValidExternalID refuses, is 0, unknown.
func IMDb(id string) uint64 {
	digits, ok := strings.CutPrefix(id, "tt")
	if !ok || digits == "" || strings.TrimLeft(digits, "0123456789") != "" {
		return 0
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	if err != nil || !media.ValidExternalID(n) {
		return 0
	}
	return n
}

// OriginalLang is the language the arr names as an original or a metadata
// language; zero when absent or unknown.
func OriginalLang(l *arrapi.Language) language.Tag {
	if l == nil {
		return language.Tag{}
	}
	t, _ := languageName(l.Name)
	return t
}

// AudioLangs maps each audio track's language, in track order, through
// languageName, dropping unknown entries and duplicates.
func AudioLangs(mi *arrapi.MediaInfo) []language.Tag {
	if mi == nil {
		return nil
	}
	var out []language.Tag
	for _, name := range mi.AudioLanguages {
		t, ok := languageName(name)
		if !ok || slices.Contains(out, t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// FirstDay is the earliest of days, zero ones left out, as "2002-12-20"; "" for none.
func FirstDay(days ...time.Time) string {
	days = slices.DeleteFunc(slices.Clone(days), time.Time.IsZero)
	if len(days) == 0 {
		return ""
	}
	return slices.MinFunc(days, time.Time.Compare).Format(time.DateOnly)
}

// AltTitles drops empty titles and case-insensitive duplicates of primary
// and of each other, keeping the first of each in order.
func AltTitles(primary string, titles []string) []string {
	seen := []string{strings.ToLower(primary)}
	var out []string
	for _, t := range titles {
		folded := strings.ToLower(t)
		if t == "" || slices.Contains(seen, folded) {
			continue
		}
		seen = append(seen, folded)
		out = append(out, t)
	}
	return out
}
