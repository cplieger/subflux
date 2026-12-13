// Package formschema is the form-shaped half of every settings section: a
// schema of typed fields, the decoder that reads a section's YAML node by
// that schema, and the marks that tell the settings document which scalars
// are safe to show.
package formschema

import (
	"strings"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/errtext"
)

// Kind is how a field's scalar text is read.
type Kind uint8

// The kinds a Field's text is read as; the zero Kind is none of them.
const (
	String Kind = iota + 1
	Secret
	Bool
	Int
	DurationMs
	Enum
	StringList
)

var kindNames = []string{"string", "secret", "bool", "int", "duration_ms", "enum", "string_list"}

var errUnknownKind = errtext.New("the field kind is unknown")

// MarshalText answers the kind's snake_case name and refuses the zero Kind.
func (k Kind) MarshalText() ([]byte, error) {
	if k < String || k > StringList {
		return nil, errtext.Errorf("%w: %d", errUnknownKind, k)
	}
	return []byte(kindNames[k-1]), nil
}

// UnmarshalText reads a snake_case kind name, refusing every other spelling.
func (k *Kind) UnmarshalText(b []byte) error {
	for v := String; v <= StringList; v++ {
		if kindNames[v-1] == string(b) {
			*k = v
			return nil
		}
	}
	return errtext.Errorf("%w: %d bytes", errUnknownKind, len(b))
}

// Schema is a section's flat fields, in form order.
type Schema struct{ Fields []Field }

// Field is one key of a section.
type Field struct {
	Key, Label, Help string
	// Default is the value Decode applies when the key is absent, in the
	// key's own YAML spelling, a flow sequence such as "[a, b]" for a
	// StringList; "" means no default.
	Default string
	// Enum lists an Enum field's accepted values, or a StringList's accepted
	// elements; an empty Enum leaves a StringList's elements open.
	Enum []string
	// Min and Max bound an Int, or a DurationMs in milliseconds, inclusively.
	// Set both, with Min <= Max, or neither: both zero leave it unbounded,
	// and one alone bounds the other side at zero.
	Min, Max int64
	Kind     Kind
	// Required refuses an absent key, and for String and Secret an empty one.
	Required bool
	// BootOnly marks a key read only at startup: BootOnlyChanges refuses a
	// change to it, and a form renders it read-only.
	BootOnly bool
	// Identity is what an edit of the value can change about the data an
	// entry reads, for a section whose entries name external data (media
	// sources). A Secret field counts as IdentityConnection.
	Identity Identity
}

// Identity is what an edit of a field can reach. The zero value is the
// safe reading: an unmarked field may select other data.
type Identity uint8

const (
	// IdentityScope selects what is read, such as a library: an edit may
	// reach other data.
	IdentityScope Identity = iota
	// IdentityConnection only says where or how the app answers, such as an
	// address or a credential: an edit reaches other data only if the app
	// behind it is another instance.
	IdentityConnection
	// IdentityDisplay is shown or linked only, never read through.
	IdentityDisplay
)

// FieldError is one refused value: Path is relative to the node Decode was
// given until Prefix makes it absolute, and Code is the errcode field code
// the API answers for it. Path and Message hold subflux's words and the
// owner's own config values, never server or library text; Message is for
// logs and Failure reads, since the API words a field by its Code.
type FieldError struct {
	Path    string
	Code    errcode.Code
	Message string
}

// Error is "the setting <Path> is refused: <Message>", or Message alone at
// the empty path, so a constructor can return the field it refuses as an
// error.
func (e *FieldError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return "the setting " + e.Path + " is refused: " + e.Message
}

// Said renders the path and the message, as Error does.
func (e *FieldError) Said() errtext.Said { return errtext.Say("%s", errtext.Own(e.Error())) }

// PlainTag marks a value a schema decoded as safe to show; UnchangedTag is
// what a read shows and a Save sends in place of a value kept as stored.
const (
	PlainTag     = "!plain"
	UnchangedTag = "!unchanged"
)

// Prefix returns errs with each path made absolute under prefix: a path
// starting with an index joins without a dot, and an empty path is prefix.
func Prefix(prefix string, errs []FieldError) []FieldError {
	out := make([]FieldError, 0, len(errs))
	for _, e := range errs {
		e.Path = joinPath(prefix, e.Path)
		out = append(out, e)
	}
	return out
}

// Child is key's path under the mapping at path, so every producer spells one
// key alike: a member when key is a member name of errcode's path grammar,
// else an element when key fits one, else path itself. At the root an element
// stays outside errcode's grammar until Prefix puts a member before it.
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
