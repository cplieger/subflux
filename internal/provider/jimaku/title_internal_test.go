package jimaku

import "testing"

func TestEntryTitle(t *testing.T) {
	e := entry{Name: "1 Litre no Namida", EnglishName: "One Litre of Tears", JapaneseName: "１リットルの涙"}
	for _, c := range []struct {
		name   string
		want   string
		titles []string
	}{
		{"the romaji name asked", "1 Litre no Namida", []string{"1 litre no namida"}},
		{"the English name among others", "One Litre of Tears", []string{"Ichi Rittoru", "One Litre of Tears"}},
		{"the Japanese name asked", "１リットルの涙", []string{"１リットルの涙"}},
		{"no name asked", "One Litre of Tears", []string{"Other"}},
	} {
		if got := e.title(c.titles); got != c.want {
			t.Errorf("%s: title = %q, want %q", c.name, got, c.want)
		}
	}
	if got := (&entry{Name: "Gan"}).title(nil); got != "Gan" {
		t.Errorf("no English name: title = %q, want the romaji one", got)
	}
}
