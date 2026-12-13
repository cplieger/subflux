package formschema

import (
	"cmp"
	"strings"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/errtext"
)

// RefusedError is an activation's refusal of a Save on the user's values:
// settings restores the baseline and answers Fields as field errors, not
// ErrActivation.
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
// errcode's grammar, the whole document's "" among them, is left out, as
// httpwire leaves out such a field of its own; nil when none is left.
func (r *RefusedError) Unwrap() error { return apiFields(r.Fields...) }

// Unwrap is e as the API answers it, as RefusedError.Unwrap does.
func (e *FieldError) Unwrap() error { return apiFields(*e) }

func apiFields(fields ...FieldError) error {
	var out errcode.FieldErrors
	for _, f := range fields {
		if (errcode.Field{Path: f.Path, Code: errcode.FieldMalformed}).Valid() {
			out = append(out, errcode.Field{Path: f.Path, Code: f.Code})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
