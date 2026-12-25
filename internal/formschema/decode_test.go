package formschema

import (
	"slices"
	"testing"

	"github.com/cplieger/go/errcode"
)

func TestDecodeKeepsScalarText(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "api_key", Kind: Secret}, {Key: "name", Kind: String}, {Key: "on", Kind: Bool}}}
	for _, text := range []string{"0123", "1e3", "0x1F", "true", "0.10", "~x"} {
		t.Run(text, func(t *testing.T) {
			vals, errs := s.Decode(section(t, "api_key: "+text+"\nname: "+text+"\n"))
			if len(errs) != 0 {
				t.Fatalf("errors: %v", errs)
			}
			if got := vals.Secret("api_key"); got != text {
				t.Errorf("Secret = %q, want %q", got, text)
			}
			if got := vals.String("name"); got != text {
				t.Errorf("String = %q, want %q", got, text)
			}
		})
	}
	vals, errs := s.Decode(section(t, `on: "true"`))
	if got := vals.Bool("on"); len(errs) != 0 || !got {
		t.Errorf(`Bool from "true" = %v, %v; want true`, got, errs)
	}
}

func TestDecodeAppliesDefaults(t *testing.T) {
	s := Schema{Fields: []Field{
		{Key: "enabled", Kind: Bool, Default: "false"},
		{Key: "hash", Kind: Bool, Default: "true"},
		{Key: "format", Kind: String, Default: "json"},
		{Key: "path", Kind: String},
	}}
	vals, errs := s.Decode(section(t, "enabled: true\n"))
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if b := vals.Bool("enabled"); !b {
		t.Error("enabled lost its written value")
	}
	if h := vals.Bool("hash"); !h {
		t.Error("hash = false, want the default true")
	}
	if f := vals.String("format"); f != "json" {
		t.Errorf("format = %q, want the default json", f)
	}
	if p := vals.String("path"); p != "" {
		t.Errorf("an absent key with no default reads %q, want its zero value", p)
	}
	vals, errs = s.Decode(nil)
	if f := vals.String("format"); len(errs) != 0 || f != "json" {
		t.Errorf("absent section: format = %q, errors %v; want the default", f, errs)
	}
	bad := Schema{Fields: []Field{{Key: "a", Kind: Bool, Default: "x"}, {Key: "b", Kind: Bool, Default: "yes"}}}
	if _, errs := bad.Decode(nil); !slices.Equal(errPaths(errs), []string{"a", "b"}) {
		t.Errorf("invalid defaults: errors %v, want one per field", errs)
	}
}

func TestDecodeRequired(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "url", Kind: String, Required: true}, {Key: "key", Kind: Secret, Required: true}}}
	_, errs := s.Decode(section(t, "url: ''\nkey: ''\n"))
	if !slices.Equal(errPaths(errs), []string{"url", "key"}) {
		t.Errorf("empty required values: errors %v", errs)
	}
	_, errs = s.Decode(nil)
	if !slices.Equal(errPaths(errs), []string{"url", "key"}) {
		t.Errorf("absent required keys: errors %v", errs)
	}
}

func TestDecodeRefusesUnknownKey(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "a", Kind: String}}}
	vals, errs := s.Decode(section(t, "a: x\nb: y\na: z\n"))
	if !slices.Equal(errs, []FieldError{{"b", errcode.FieldUnknown, "unknown key"}, {"a", errcode.FieldDuplicate, "key is set twice"}}) {
		t.Errorf("errors = %v", errs)
	}
	if got := vals.String("a"); got != "x" {
		t.Errorf("a = %q, want the first value", got)
	}
	if _, errs := s.Decode(section(t, "- a\n")); !slices.Equal(errs, []FieldError{{"", errcode.FieldMalformed, "must be a mapping"}}) {
		t.Errorf("a sequence section: errors %v", errs)
	}
	if _, errs := s.Decode(section(t, "? [k]\n: v\n")); len(errs) != 1 || errs[0].Path != "" {
		t.Errorf("a non-scalar key: errors %v", errs)
	}
}

func TestDecodeNullIsAbsent(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "a", Kind: String, Default: "x"}, {Key: "b", Kind: String}, {Key: "c", Kind: String, Required: true}}}
	vals, errs := s.Decode(section(t, "a: ~\nb: null\nc:\n"))
	if !slices.Equal(errs, []FieldError{{"c", errcode.FieldRequired, "required"}}) {
		t.Errorf("errors = %v, want c required", errs)
	}
	if a := vals.String("a"); a != "x" {
		t.Errorf("a null value did not take the default: %q", a)
	}
	if b := vals.String("b"); b != "" {
		t.Errorf("a null string reads %q", b)
	}
	if vals, errs := s.Decode(section(t, "b: 'null'\nc: x")); len(errs) != 0 {
		t.Errorf("quoted null: %v", errs)
	} else if b := vals.String("b"); b != "null" {
		t.Errorf("quoted null read as %q", b)
	}
}

func TestIsNull(t *testing.T) {
	m := section(t, "plain: ~\nword: null\nNull: Null\nupper: NULL\nempty:\ntagged: !!null ~\nstr: !!str ~\nmarked: ~\nquoted: 'null'\ndq: \"\"\ntext: nil\nlist: []\n")
	valueNode(m, "marked").Tag = PlainTag
	for key, want := range map[string]bool{
		"plain": true, "word": true, "Null": true, "upper": true, "empty": true, "tagged": true,
		"str": false, "marked": false, "quoted": false, "dq": false, "text": false, "list": false,
	} {
		t.Run(key, func(t *testing.T) {
			if got := IsNull(valueNode(m, key)); got != want {
				t.Errorf("IsNull = %v, want %v", got, want)
			}
		})
	}
}

func TestDecodeRefusesTheWrongShape(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "on", Kind: Bool}, {Key: "s", Kind: String}}}
	for _, c := range []struct{ src, path string }{{"on: yes", "on"}, {"on: [true]", "on"}, {"s: [a]", "s"}, {"s: {b: c}", "s"}} {
		t.Run(c.src, func(t *testing.T) {
			if _, errs := s.Decode(section(t, c.src)); !slices.Equal(errPaths(errs), []string{c.path}) {
				t.Errorf("errors = %v, want one at %s", errs, c.path)
			}
		})
	}
	if vals, errs := s.Decode(section(t, "on: FALSE")); len(errs) != 0 || vals.Bool("on") {
		t.Errorf("on = %v, %v; want false", vals.Bool("on"), errs)
	}
}

func TestParseBool(t *testing.T) {
	for text, want := range map[string]struct{ value, ok bool }{
		"true": {true, true}, "True": {true, true}, "TRUE": {true, true},
		"false": {false, true}, "False": {false, true}, "FALSE": {false, true},
		"yes": {}, "1": {}, "tRUE": {}, "": {},
	} {
		t.Run(text, func(t *testing.T) {
			if value, ok := ParseBool(text); value != want.value || ok != want.ok {
				t.Errorf("ParseBool(%q) = %v, %v; want %v, %v", text, value, ok, want.value, want.ok)
			}
		})
	}
}

func TestDecodeRefusesSharedNodes(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "a", Kind: String}, {Key: "key", Kind: Secret}}}
	m := section(t, "a: &x s3cret\nkey: *x\n")
	_, errs := s.Decode(m)
	if !slices.Equal(errPaths(errs), []string{"a", "key"}) {
		t.Errorf("errors = %v, want each shared value refused", errs)
	}
	if tag := valueNode(m, "a").Tag; tag == PlainTag {
		t.Error("an anchored scalar was marked, unmasking its alias")
	}
}
