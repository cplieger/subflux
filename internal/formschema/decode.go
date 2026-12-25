package formschema

import (
	"slices"

	"github.com/cplieger/go/errcode"
	"go.yaml.in/yaml/v4"
)

const msgRequired = "required"

// Decode reads n, a section's mapping (nil when the section is absent), by
// the schema. Every scalar is read from its text by its field's Kind,
// whatever its YAML tag, and a scalar tagged !!null (IsNull) is absent, so an
// explicit !!str ~ is the string ~. Unknown and repeated keys, anchors and
// aliases, and values failing their field's rules are field errors at
// section-relative paths; Values holds every field whatever the errors. Each
// non-null scalar it reads for a non-Secret field is retagged PlainTag in n,
// whatever errors other fields have.
func (s Schema) Decode(n *yaml.Node) (Values, []FieldError) {
	present, errs := s.collect(n)
	vals := Values{}
	for i := range s.Fields {
		f := &s.Fields[i]
		vals[f.Key] = value{kind: f.Kind}
		v, ok := present[f.Key]
		if !ok || IsNull(v) {
			errs = append(errs, s.absent(f, vals)...)
			continue
		}
		if sharesNodes(v) {
			errs = append(errs, FieldError{f.Key, errcode.FieldMalformed, "YAML anchors and aliases are not supported; repeat the value or use ${SUBFLUX_...}"})
			continue
		}
		val, ferrs := decodeField(f, v)
		if f.Kind != Secret {
			markScalar(v)
		}
		if len(ferrs) > 0 {
			errs = append(errs, ferrs...)
			continue
		}
		vals[f.Key] = val
	}
	return vals, errs
}

// collect indexes n's keys, refusing a non-mapping, unknown keys and repeats.
func (s Schema) collect(n *yaml.Node) (map[string]*yaml.Node, []FieldError) {
	present := map[string]*yaml.Node{}
	if n == nil || IsNull(n) {
		return present, nil
	}
	if n.Kind != yaml.MappingNode {
		return present, []FieldError{{"", errcode.FieldMalformed, "must be a mapping"}}
	}
	var errs []FieldError
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		switch {
		case k.Kind != yaml.ScalarNode:
			errs = append(errs, FieldError{"", errcode.FieldMalformed, "keys must be plain names"})
		case !slices.ContainsFunc(s.Fields, func(f Field) bool { return f.Key == k.Value }):
			errs = append(errs, FieldError{Child("", k.Value), errcode.FieldUnknown, "unknown key"})
		case present[k.Value] != nil:
			errs = append(errs, FieldError{Child("", k.Value), errcode.FieldDuplicate, "key is set twice"})
		default:
			present[k.Value] = n.Content[i+1]
		}
	}
	return present, errs
}

// absent applies f's default, or refuses a required key.
func (Schema) absent(f *Field, vals Values) []FieldError {
	if f.Default == "" {
		if f.Required {
			return []FieldError{{f.Key, errcode.FieldRequired, msgRequired}}
		}
		return nil
	}
	val, _, msg := parseText(f, f.Default)
	if msg != "" {
		return []FieldError{{f.Key, errcode.FieldMalformed, "invalid default: " + msg}}
	}
	vals[f.Key] = val
	return nil
}

func decodeField(f *Field, v *yaml.Node) (value, []FieldError) {
	if v.Kind != yaml.ScalarNode {
		return value{}, []FieldError{{f.Key, errcode.FieldMalformed, "must be a single value"}}
	}
	val, code, msg := parseText(f, scalarText(v))
	if msg != "" {
		return value{}, []FieldError{{f.Key, code, msg}}
	}
	return val, nil
}

// scalarText is a scalar's text as written: a tag never reinterprets it, so
// api_key: 0123 stays 0123.
func scalarText(n *yaml.Node) string { return n.Value }

// parseText reads text by f's kind; a non-empty message refuses it with
// code.
func parseText(f *Field, text string) (val value, code errcode.Code, msg string) {
	switch f.Kind {
	case String, Secret:
		if f.Required && text == "" {
			return value{}, errcode.FieldRequired, msgRequired
		}
		return value{kind: f.Kind, text: text}, "", ""
	case Bool:
		if b, ok := ParseBool(text); ok {
			return value{kind: Bool, b: b}, "", ""
		}
		return value{}, errcode.FieldMalformed, "must be true or false"
	default:
		return value{}, errcode.FieldMalformed, "unknown field kind"
	}
}

// markScalar marks v when it is a scalar; a value of the wrong shape stays
// unmarked.
func markScalar(v *yaml.Node) {
	if v.Kind == yaml.ScalarNode {
		v.Tag = PlainTag
	}
}

// IsNull reports whether n, which must not be nil, is a scalar tagged
// !!null, written or resolved: a plain "", ~, null, Null or NULL, or an
// explicit !!null. A tag decides, so !!str ~ and a PlainTag mark are not
// null; no mark reaches a null, since Decode and the hand walks read before
// they mark.
func IsNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

// ParseBool reads a YAML 1.2 core-schema boolean's text (true, True, TRUE,
// false, False, FALSE); ok is false for every other text.
func ParseBool(text string) (value, ok bool) {
	switch text {
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	}
	return false, false
}
