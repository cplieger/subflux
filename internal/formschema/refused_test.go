package formschema

import (
	"errors"
	"slices"
	"testing"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpwire/httpwiretest"
)

func TestOwnerTypes(t *testing.T) {
	httpwiretest.Sentinels(t, Owner)
}

func TestChildSpellsAKeyInErrcodesGrammar(t *testing.T) {
	for _, c := range []struct{ path, key, want string }{
		{"search.min_fit_by_target", "fr", "search.min_fit_by_target.fr"},
		{"search.min_fit_by_target", "pt-BR", "search.min_fit_by_target[pt-BR]"},
		{"providers", "a.b", "providers[a.b]"},
		{"", "bogus", "bogus"},
		{"", "9lives", "[9lives]"},
	} {
		if got := Child(c.path, c.key); got != c.want {
			t.Errorf("Child(%q, %q) = %q, want %q", c.path, c.key, got, c.want)
		}
	}
	if got := Prefix("auth", []FieldError{{Child("", "bo-gus"), errcode.FieldUnknown, "unknown key"}})[0].Path; got != "auth[bo-gus]" {
		t.Errorf("an element key under a prefix is %q, want auth[bo-gus]", got)
	}
}

// TestRefusalUnwrapsToAPIFields: a refusal unwraps to its fields in errcode's
// shape, leaving out the whole document's field and a path errcode refuses,
// and to nil when no field is left.
func TestRefusalUnwrapsToAPIFields(t *testing.T) {
	r := &RefusedError{Fields: []FieldError{
		{"auth.bogus", errcode.FieldUnknown, "unknown key"},
		{"", errcode.FieldMalformed, "config.yaml would be larger than 1 MiB"},
		{"providers[a]b", errcode.FieldMalformed, "a key errcode refuses"},
		{"search.min_fit_by_target[pt-BR]", errcode.FieldEnum, "must be one of exact, close"},
	}}
	got, ok := errors.AsType[errcode.FieldErrors](r)
	want := errcode.FieldErrors{{Path: "auth.bogus", Code: errcode.FieldUnknown}, {Path: "search.min_fit_by_target[pt-BR]", Code: errcode.FieldEnum}}
	if !ok || !slices.Equal(got, want) {
		t.Errorf("the refusal unwraps to %v, %v; want %v", got, ok, want)
	}
	if err := (&RefusedError{Fields: []FieldError{{Message: "changed on disk"}}}).Unwrap(); err != nil {
		t.Errorf("a whole-document refusal unwraps to %v, want nil", err)
	}
	fe := &FieldError{"url", errcode.FieldMalformed, "must be an absolute URL"}
	if got, ok := errors.AsType[errcode.FieldErrors](fe); !ok || !slices.Equal(got, errcode.FieldErrors{{Path: "url", Code: errcode.FieldMalformed}}) {
		t.Errorf("a field error unwraps to %v, %v", got, ok)
	}
}
