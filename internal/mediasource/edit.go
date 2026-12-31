package mediasource

import "slices"

// Edit is how a source differs from what it was.
type Edit uint8

const (
	// EditNone is no difference.
	EditNone Edit = iota
	// EditLink is only another public address: nothing read moves.
	EditLink
	// EditConnection is another address or key: it lists the same only if the
	// app behind it is the same install.
	EditConnection
	// EditContent is another type, other path mappings or exclude tags.
	EditContent
)

// Compare answers how cur differs from prev, the same source before.
func Compare(prev, cur *Config) Edit {
	switch {
	case prev.Type != cur.Type || !slices.Equal(prev.PathMappings, cur.PathMappings) || !sameExclusions(prev.ExcludeTags, cur.ExcludeTags):
		return EditContent
	case prev.URL != cur.URL || !prev.APIKey.Equal(cur.APIKey):
		return EditConnection
	case prev.PublicURL != cur.PublicURL:
		return EditLink
	}
	return EditNone
}

// sameExclusions compares two lists of exclude tags, no list and an empty one
// apart.
func sameExclusions(a, b []string) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}
