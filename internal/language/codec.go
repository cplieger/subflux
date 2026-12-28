package language

import (
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
)

// MarshalText is the canonical text, empty for the zero Tag.
func (t Tag) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// UnmarshalText decodes wire and config input strictly: empty text is the zero
// Tag, and any text other than a tag's canonical text is refused, naming the
// canonical spelling when it parses. Stored state decodes through Parse.
func (t *Tag) UnmarshalText(b []byte) error {
	s := string(b)
	tag, ok := Parse(s)
	switch {
	case !ok:
		return errtext.Errorf("a %d-byte value is not a language tag", len(s))
	case tag.String() != s:
		return errtext.Errorf("the tag is not canonical; use %q", errtext.Own(tag.String()))
	}
	*t = tag
	return nil
}

var (
	variantNames   = []string{"", "standard", "hi", "forced"}
	closenessNames = []string{"", "identical", "same_language", "other_region", "intelligible", "other_script", "unrelated"}
	classNames     = []string{"", "exact", "substitute", "manual_only", "unrelated"}
)

// MarshalText is standard, hi or forced.
func (v Variant) MarshalText() ([]byte, error) {
	return enumtext.Marshal(variantNames, "variant", v)
}

// UnmarshalText refuses every spelling but MarshalText's.
func (v *Variant) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(variantNames, "variant", b, v)
}

// Values lists the words MarshalText writes.
func (Variant) Values() []string { return enumtext.Values(variantNames) }

// MarshalText is identical, same_language, other_region, intelligible,
// other_script or unrelated.
func (c Closeness) MarshalText() ([]byte, error) {
	return enumtext.Marshal(closenessNames, "closeness", c)
}

// UnmarshalText refuses every spelling but MarshalText's.
func (c *Closeness) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(closenessNames, "closeness", b, c)
}

// Values lists the words MarshalText writes.
func (Closeness) Values() []string { return enumtext.Values(closenessNames) }

// MarshalText is exact, substitute, manual_only or unrelated.
func (c Class) MarshalText() ([]byte, error) {
	return enumtext.Marshal(classNames, "class", c)
}

// UnmarshalText refuses every spelling but MarshalText's.
func (c *Class) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(classNames, "class", b, c)
}

// Values lists the words MarshalText writes.
func (Class) Values() []string { return enumtext.Values(classNames) }
