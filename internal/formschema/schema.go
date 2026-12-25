// Package formschema is the form-shaped half of every settings section: a
// schema of typed fields, the decoder that reads a section's YAML node by
// that schema, and the marks that tell the settings document which scalars
// are safe to show.
package formschema

import (
	"strings"

	"github.com/cplieger/go/errcode"
)

// Kind is how a field's scalar text is read.
type Kind uint8

// The kinds a Field's text is read as; the zero Kind is none of them.
const (
	String Kind = iota + 1
	Secret
	Bool
)

var kindNames = []string{"string", "secret", "bool"}

// Schema is a section's flat fields, in form order.
type Schema struct{ Fields []Field }

// Field is one key of a section.
type Field struct {
	Key string
	// Help says where a key comes from, a whole sentence.
	Help string
	// Default is the value Decode applies when the key is absent, in the
	// key's own YAML spelling; "" means no default.
	Default string
	Kind    Kind
	// Required refuses an absent key, and for String and Secret an empty one.
	Required bool
}

// FieldError is one refused value: Path is relative to the node Decode was
// given, and Code is the errcode field code for it. Path and Message hold
// subflux's words and the owner's own config values, never server or library
// text; Message is for logs, since the API words a field by its Code.
type FieldError struct {
	Path    string
	Code    errcode.Code
	Message string
}

// PlainTag marks a value a schema decoded as safe to show.
const PlainTag = "!plain"

// Child is key's path under the mapping at path, so every producer spells one
// key alike: a member when key is a member name of errcode's path grammar,
// else an element when key fits one, else path itself.
func Child(path, key string) string {
	switch {
	case !strings.ContainsAny(key, ".[") && (errcode.Field{Path: key, Code: errcode.FieldMalformed}).Valid():
		return joinPath(path, key)
	case (errcode.Field{Path: "k[" + key + "]", Code: errcode.FieldMalformed}).Valid():
		return path + "[" + key + "]"
	default:
		return path
	}
}

func joinPath(prefix, path string) string {
	switch {
	case prefix == "":
		return path
	case path == "":
		return prefix
	case strings.HasPrefix(path, "["):
		return prefix + path
	default:
		return prefix + "." + path
	}
}
