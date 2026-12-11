package formschema

import (
	"cmp"
	"strings"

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
