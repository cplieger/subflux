package formschema

import (
	"slices"
	"testing"
)

func TestValuesReadTypedValue(t *testing.T) {
	s := Schema{Fields: []Field{
		{Key: "s", Kind: String},
		{Key: "k", Kind: Secret},
		{Key: "on", Kind: Bool},
		{Key: "s0", Kind: String},
		{Key: "on0", Kind: Bool},
		{Key: "sd", Kind: String, Default: "9"},
		{Key: "ond", Kind: Bool, Default: "true"},
		{Key: "bad", Kind: Bool},
	}}
	vals, errs := s.Decode(section(t, "s: x\nk: key\non: true\nbad: zero\n"))
	if !slices.Equal(errPaths(errs), []string{"bad"}) {
		t.Fatalf("errors = %v, want only bad", errs)
	}
	zero, _ := Schema{Fields: []Field{{Key: "z"}}}.Decode(section(t, "z: x\n"))
	t.Run("present", func(t *testing.T) {
		if vals.String("s") != "x" || vals.Secret("k") != "key" || !vals.Bool("on") {
			t.Errorf("got %v", vals)
		}
	})
	t.Run("absent reads the zero value", func(t *testing.T) {
		if vals.String("s0") != "" || vals.Bool("on0") {
			t.Errorf("got %v", vals)
		}
	})
	t.Run("a refused field reads the zero value", func(t *testing.T) {
		if vals.Bool("bad") {
			t.Error("bad = true")
		}
	})
	t.Run("absent reads the default", func(t *testing.T) {
		if vals.String("sd") != "9" || !vals.Bool("ond") {
			t.Errorf("got %q, %v", vals.String("sd"), vals.Bool("ond"))
		}
	})
	for _, c := range []struct {
		name string
		read func()
		want string
	}{
		{"String of a Secret", func() { vals.String("k") }, `formschema: field "k" is secret, read as string`},
		{"Secret of a String", func() { vals.Secret("s") }, `formschema: field "s" is string, read as secret`},
		{"String of an absent Bool", func() { vals.String("on0") }, `formschema: field "on0" is bool, read as string`},
		{"Bool of a String", func() { vals.Bool("s") }, `formschema: field "s" is string, read as bool`},
		{"a key the schema lacks", func() { vals.String("nope") }, `formschema: no field "nope"`},
		{"a field of no Kind", func() { zero.String("z") }, `formschema: field "z" is kind 0, read as string`},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != c.want {
					t.Errorf("panic %v, want %q", got, c.want)
				}
			}()
			c.read()
		})
	}
}
