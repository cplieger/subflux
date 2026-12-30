package subtitlefile

import "testing"

func TestCorrected(t *testing.T) {
	const stem = "Movie.2021"
	for name, want := range map[string]string{
		"Movie.2021.pob.srt":              "Movie.2021.pt-BR.srt",
		"Movie.2021.POB.sdh.forced.2.ass": "Movie.2021.pt-BR.sdh.forced.2.ass",
		"Movie.2021.cht.hi.SRT":           "Movie.2021.zh-TW.hi.SRT",
		"Movie.2021.chs.srt":              "Movie.2021.zh-CN.srt",
		"Movie.2021.pt-BR.srt":            "", // right already
		"Movie.2021.por.srt":              "", // every server reads it
		"Movie.2021.srt":                  "", // no language
		"Movie.2021.pob.sub":              "", // its .idx would keep the old name
		"Movie.2021.pob.commentary.srt":   "", // no name subflux knows
		"Other.pob.srt":                   "", // another video's
	} {
		if got, ok := Corrected(stem, name); got != want || ok != (want != "") {
			t.Errorf("Corrected(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	// The accent of the stem is written in the other of its two forms and stays so.
	if got, _ := Corrected("Amélie", "Ame\u0301lie.pob.srt"); got != "Ame\u0301lie.pt-BR.srt" {
		t.Errorf("a name with a separate accent becomes %q", got)
	}
}
