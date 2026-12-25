package formschema

import (
	"fmt"
)

// value is one decoded field.
type value struct {
	text string
	kind Kind
	b    bool
}

// Values holds a section's decoded fields by key: every field of the
// schema, an absent one as its default or its type's zero value. Presence is
// Schema.Required's and Field.Default's to own, never a reader's.
type Values map[string]value

// get is key's value. Asking for a key the schema lacks, or by a Kind its
// field does not have, is a programming fault and panics.
func (vs Values) get(key string, kind Kind) value {
	v, ok := vs[key]
	if !ok {
		panic(fmt.Sprintf("formschema: no field %q", key))
	}
	if v.kind != kind {
		panic(fmt.Sprintf("formschema: field %q is %s, read as %s", key, kindName(v.kind), kindName(kind)))
	}
	return v
}

func kindName(k Kind) string {
	if k >= String && k <= Bool {
		return kindNames[k-1]
	}
	return fmt.Sprintf("kind %d", k)
}

// String answers a String field's text.
func (vs Values) String(key string) string { return vs.get(key, String).text }

// Secret answers a Secret field's text.
func (vs Values) Secret(key string) string { return vs.get(key, Secret).text }

// Bool answers a Bool field.
func (vs Values) Bool(key string) bool { return vs.get(key, Bool).b }
