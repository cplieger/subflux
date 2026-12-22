package media

import (
	"testing"

	"github.com/cplieger/go/health/v2"
	"pgregory.net/rapid"
)

// TestValidIDIsAConditionID: every id of 1 to 32 bytes of [a-z0-9-], the
// longest included, passes ValidID and is a health condition id too.
func TestValidIDIsAConditionID(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		id := rapid.StringMatching(`[a-z0-9-]{1,32}`).Draw(t, "id")
		if !ValidID(id) || !health.ValidID(id) {
			t.Fatalf("ValidID(%q) = %v, health.ValidID = %v; want both true", id, ValidID(id), health.ValidID(id))
		}
	})
	const longest = "a-9a-9a-9a-9a-9a-9a-9a-9a-9a-9a-"
	if len(longest) != 32 || !ValidID(longest) || !health.ValidID(longest) {
		t.Errorf("the %d-byte id %q is refused", len(longest), longest)
	}
}
