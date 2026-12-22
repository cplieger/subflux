package formschema

import (
	"cmp"
	"strings"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/errtext"
)

// RefusedError is an activation's refusal of the user's values, at Boot or
// in a Save, which settings reports as Fields' field errors, never as an
// activation failure.
type RefusedError struct{ Fields []FieldError }

func (r *RefusedError) Error() string { return r.Said().String() }

// Said names the refused fields by their paths, which the schema built;
// a field's Message is the caller's to read from Fields.
func (r *RefusedError) Said() errtext.Said {
	paths := make([]string, 0, len(r.Fields))
	for _, f := range r.Fields {
		paths = append(paths, cmp.Or(f.Path, "the entry"))
	}
	return errtext.Say("these fields are refused: %s", errtext.Own(strings.Join(paths, ", ")))
}

// Unwrap is Fields as the API answers them: a field whose path is outside
// errcode's grammar or over 4096 bytes, the whole document's "" among them, is
// left out; nil when none is left.
func (r *RefusedError) Unwrap() error { return apiFields(r.Fields...) }

// Unwrap is e as the API answers it, as RefusedError.Unwrap does.
func (e *FieldError) Unwrap() error { return apiFields(*e) }

// maxAPIPath is httpwire's bound on an envelope string: a field path over it
// turns the whole answer into internal_error.
const maxAPIPath = 4096

// apiFields answers a field with no Code as malformed, since httpwire refuses
// a field without one.
func apiFields(fields ...FieldError) error {
	var out errcode.FieldErrors
	for _, f := range fields {
		if len(f.Path) <= maxAPIPath && (errcode.Field{Path: f.Path, Code: errcode.FieldMalformed}).Valid() {
			out = append(out, errcode.Field{Path: f.Path, Code: cmp.Or(f.Code, errcode.FieldMalformed)})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
