package enumtext_test

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/enumtext"
)

type colour uint8

var words = []string{1: "red", 3: "blue"}

func TestWordsRoundTrip(t *testing.T) {
	for v, word := range map[colour]string{1: "red", 3: "blue"} {
		b, err := enumtext.Marshal(words, "colour", v)
		if err != nil || string(b) != word {
			t.Errorf("Marshal(%d) = %q, %v; want %q", v, b, err, word)
		}
		var got colour
		if err := enumtext.Unmarshal(words, "colour", []byte(word), &got); err != nil || got != v {
			t.Errorf("Unmarshal(%q) = %d, %v; want %d", word, got, err, v)
		}
	}
}

func TestValueWithoutAWordIsRefused(t *testing.T) {
	for _, v := range []colour{0, 2, 4, 255} {
		if b, err := enumtext.Marshal(words, "colour", v); err == nil {
			t.Errorf("Marshal(%d) = %q, want a refusal", v, b)
		}
	}
}

func TestUnknownWordIsRefused(t *testing.T) {
	for _, word := range []string{"", "Red", "green", "red "} {
		got := colour(3)
		if err := enumtext.Unmarshal(words, "colour", []byte(word), &got); err == nil || got != 3 {
			t.Errorf("Unmarshal(%q) = %v and set %d, want a refusal that changes nothing", word, err, got)
		}
	}
}

func TestValuesListsEachWordInOrder(t *testing.T) {
	if got := enumtext.Values(words); !slices.Equal(got, []string{"red", "blue"}) {
		t.Errorf("Values = %q, want red and blue", got)
	}
	if words[1] != "red" || words[3] != "blue" {
		t.Errorf("Values changed the table to %q", words)
	}
}
