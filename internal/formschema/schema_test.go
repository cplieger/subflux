package formschema

import (
	"strings"
	"testing"
)

// TestChildSpellsAKey: a key is a member, an element, or its parent's path
// when it fits neither.
func TestChildSpellsAKey(t *testing.T) {
	for _, c := range []struct{ path, key, want string }{
		{"search.min_fit_by_target", "fr", "search.min_fit_by_target.fr"},
		{"search.min_fit_by_target", "pt-BR", "search.min_fit_by_target[pt-BR]"},
		{"providers", "a.b", "providers[a.b]"},
		{"", "bogus", "bogus"},
		{"", "9lives", "[9lives]"},
		{"providers", "a/b", "providers"},
		{"server", "", "server"},
		{"providers", strings.Repeat("-", 129), "providers"},
	} {
		if got := Child(c.path, c.key); got != c.want {
			t.Errorf("Child(%q, %q) = %q, want %q", c.path, c.key, got, c.want)
		}
	}
}
