package mediasource

import (
	"slices"

	"github.com/cplieger/subflux/internal/formschema"
)

// EntryEdit is how a sources entry differs from its earlier form with the
// same ID, by the marks its kind's schema gives each field.
type EntryEdit uint8

const (
	// EntrySame is no field changed; Index is the entry's position in the
	// section, not its configuration, so a moved entry is the same.
	EntrySame EntryEdit = iota
	// EntryRekeyed is only connection fields (a Secret, or a field marked
	// IdentityConnection) changed, display-only ones aside: the entry
	// reaches the same data only if the app behind it is the same instance.
	EntryRekeyed
	// EntryChanged is the type, the path mappings, the exclude tags or a
	// field that selects what is read changed.
	EntryChanged
	// EntryCosmetic is only display-only fields changed: nothing read moves.
	EntryCosmetic
)

// CompareEntry answers how cur differs from prev, the earlier entry with
// its ID; kinds supplies the schema marking each field, and a type kinds
// lacks is EntryChanged.
func CompareEntry(kinds []AdapterKind, prev, cur *Config) EntryEdit {
	k := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cur.Type })
	if k < 0 {
		return EntryChanged
	}
	return compareEntry(kinds[k].Schema, prev, cur)
}

func compareEntry(schema formschema.Schema, prev, cur *Config) EntryEdit {
	differ := func(id formschema.Identity) bool {
		return valuesDiffer(schema, prev.Values, cur.Values, func(f formschema.Field) bool { return identity(&f) == id })
	}
	switch {
	case prev.Type != cur.Type || !slices.Equal(prev.PathMappings, cur.PathMappings) || !sameExclusions(prev.ExcludeTags, cur.ExcludeTags) ||
		differ(formschema.IdentityScope):
		return EntryChanged
	case differ(formschema.IdentityConnection):
		return EntryRekeyed
	case differ(formschema.IdentityDisplay):
		return EntryCosmetic
	}
	return EntrySame
}

// sameExclusions compares two entries' exclude_tags, an absent list and an
// explicit empty one apart.
func sameExclusions(a, b []string) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}

// identity is f's mark, a Secret counting as a connection field.
func identity(f *formschema.Field) formschema.Identity {
	if f.Kind == formschema.Secret {
		return formschema.IdentityConnection
	}
	return f.Identity
}
