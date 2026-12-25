package formschema

import (
	"reflect"

	"github.com/cplieger/go/httpwire"
)

// Owner answers a settings refusal, either error type, as invalid_body with
// the fields it unwraps to.
var Owner = &httpwire.Owner{
	Name: "formschema",
	Types: map[string]reflect.Type{
		"FieldError":   reflect.TypeFor[*FieldError](),
		"RefusedError": reflect.TypeFor[*RefusedError](),
	},
	Codes: []httpwire.OwnerCode{
		{Type: reflect.TypeFor[*RefusedError](), Code: httpwire.CodeInvalidBody},
		{Type: reflect.TypeFor[*FieldError](), Code: httpwire.CodeInvalidBody},
	},
}
