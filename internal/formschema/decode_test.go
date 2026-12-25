package formschema

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/errcode"
)

func TestKindText(t *testing.T) {
	want := map[Kind]string{String: "string", Secret: "secret", Bool: "bool", Int: "int", DurationMs: "duration_ms", Enum: "enum", StringList: "string_list"}
	for k, name := range want {
		b, err := json.Marshal(k)
		if err != nil || string(b) != `"`+name+`"` {
			t.Errorf("Marshal(%d) = %s, %v; want %q", k, b, err, name)
		}
		var back Kind
		if err := json.Unmarshal(b, &back); err != nil || back != k {
			t.Errorf("Unmarshal(%s) = %d, %v; want %d", b, back, err, k)
		}
	}
	if _, err := json.Marshal(Kind(0)); err == nil {
		t.Error("the zero Kind marshalled")
	}
	for _, bad := range []string{`"String"`, `"duration"`, `""`, `"stringlist"`} {
		var k Kind
		if err := json.Unmarshal([]byte(bad), &k); err == nil {
			t.Errorf("Unmarshal(%s) accepted as %d", bad, k)
		}
	}
}

func TestDecodeKeepsScalarText(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "api_key", Kind: Secret}, {Key: "name", Kind: String}, {Key: "n", Kind: Int}}}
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
	vals, errs := s.Decode(section(t, `n: "42"`))
	if got := vals.Int("n"); len(errs) != 0 || got != 42 {
		t.Errorf(`Int from "42" = %d, %v; want 42`, got, errs)
	}
}

func TestDecodeAppliesDefaults(t *testing.T) {
	s := Schema{Fields: []Field{
		{Key: "enabled", Kind: Bool, Default: "false"},
		{Key: "frequency", Kind: DurationMs, Default: "24h"},
		{Key: "copies", Kind: Int, Default: "7", Min: 1, Max: 1000},
		{Key: "format", Kind: Enum, Enum: []string{"json", "text"}, Default: "json"},
		{Key: "path", Kind: String},
	}}
	vals, errs := s.Decode(section(t, "enabled: true\n"))
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if b := vals.Bool("enabled"); !b {
		t.Error("enabled lost its written value")
	}
	if d := vals.Duration("frequency"); d != 24*time.Hour {
		t.Errorf("frequency = %v, want the 24h default", d)
	}
	if n := vals.Int("copies"); n != 7 {
		t.Errorf("copies = %d, want the default 7", n)
	}
	if f := vals.String("format"); f != "json" {
		t.Errorf("format = %q, want the default json", f)
	}
	if p := vals.String("path"); p != "" {
		t.Errorf("an absent key with no default reads %q, want its zero value", p)
	}
	vals, errs = s.Decode(nil)
	if n := vals.Int("copies"); len(errs) != 0 || n != 7 {
		t.Errorf("absent section: copies = %d, errors %v; want the default", n, errs)
	}
	bad := Schema{Fields: []Field{{Key: "n", Kind: Int, Default: "x"}, {Key: "l", Kind: StringList, Default: "a"}}}
	if _, errs := bad.Decode(nil); !slices.Equal(errPaths(errs), []string{"n", "l"}) {
		t.Errorf("invalid defaults: errors %v, want one per field", errs)
	}
}

func TestDecodeStringListDefaultAndEnum(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "codecs", Kind: StringList, Enum: []string{"a", "b", "c"}, Default: "[a, b]"}}}
	tests := []struct {
		name, doc string
		want      []string
		errPaths  []string
	}{
		{name: "absent takes the default", doc: "{}\n", want: []string{"a", "b"}},
		{name: "a written list replaces it", doc: "codecs: [c]\n", want: []string{"c"}},
		{name: "an empty list is kept", doc: "codecs: []\n", want: []string{}},
		{name: "an element outside the enum", doc: "codecs: [a, d, e]\n", errPaths: []string{"codecs[1]", "codecs[2]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vals, errs := s.Decode(section(t, tt.doc))
			if !slices.Equal(errPaths(errs), tt.errPaths) {
				t.Fatalf("errors %v, want paths %v", errs, tt.errPaths)
			}
			if tt.errPaths == nil && !slices.Equal(vals.StringList("codecs"), tt.want) {
				t.Errorf("codecs = %q, want %q", vals.StringList("codecs"), tt.want)
			}
		})
	}
	for _, def := range []string{"a", "[a, d]", "{a: b}", "[a, [b]]", "[a"} {
		bad := Schema{Fields: []Field{{Key: "codecs", Kind: StringList, Enum: []string{"a", "b"}, Default: def}}}
		if _, errs := bad.Decode(nil); !slices.Equal(errPaths(errs), []string{"codecs"}) {
			t.Errorf("default %q: errors %v, want one at codecs", def, errs)
		}
	}
}

func TestDecodeRequired(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "url", Kind: String, Required: true}, {Key: "hosts", Kind: StringList, Required: true}}}
	_, errs := s.Decode(section(t, "url: ''\nhosts: []\n"))
	if !slices.Equal(errPaths(errs), []string{"url", "hosts"}) {
		t.Errorf("empty required values: errors %v", errs)
	}
	_, errs = s.Decode(nil)
	if !slices.Equal(errPaths(errs), []string{"url", "hosts"}) {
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

func TestDecodeBounds(t *testing.T) {
	s := Schema{Fields: []Field{
		{Key: "n", Kind: Int, Min: 1, Max: 10},
		{Key: "neg", Kind: Int, Min: -5, Max: -1},
		{Key: "free", Kind: Int},
		{Key: "level", Kind: Enum, Enum: []string{"info", "debug"}},
		{Key: "on", Kind: Bool},
		{Key: "list", Kind: StringList},
	}}
	cases := []struct {
		src  string
		path string
	}{
		{"n: 0", "n"},
		{"n: 11", "n"},
		{"neg: 0", "neg"},
		{"neg: -6", "neg"},
		{"n: 1.5", "n"},
		{"n: [1]", "n"},
		{"level: warn", "level"},
		{"on: yes", "on"},
		{"list: a", "list"},
		{"list: [a, ~]", "list[1]"},
		{"list: [a, {b: c}]", "list[1]"},
	}
	for _, c := range cases {
		t.Run(c.src, func(t *testing.T) {
			if _, errs := s.Decode(section(t, c.src)); !slices.Equal(errPaths(errs), []string{c.path}) {
				t.Errorf("errors = %v, want one at %s", errs, c.path)
			}
		})
	}
	vals, errs := s.Decode(section(t, "n: 10\nneg: -5\nfree: -900\nlevel: debug\non: FALSE\nlist: [a, '', b]\n"))
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if n := vals.Int("free"); n != -900 {
		t.Errorf("unbounded int = %d", n)
	}
	if l := vals.StringList("list"); !slices.Equal(l, []string{"a", "", "b"}) {
		t.Errorf("list = %q", l)
	}
	if on := vals.Bool("on"); on {
		t.Errorf("on = %v, want false", on)
	}
}

func TestDecodeDurationWholeMilliseconds(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "d", Kind: DurationMs, Min: 1000, Max: 3_600_000}}}
	for src, want := range map[string]time.Duration{"d: 1s": time.Second, "d: 1500ms": 1500 * time.Millisecond, "d: 1h": time.Hour} {
		vals, errs := s.Decode(section(t, src))
		if d := vals.Duration("d"); len(errs) != 0 || d != want {
			t.Errorf("%s: %v, %v; want %v", src, d, errs, want)
		}
	}
	for _, src := range []string{"d: 999ms", "d: 2h", "d: 5", "d: soon"} {
		if _, errs := s.Decode(section(t, src)); len(errs) != 1 {
			t.Errorf("%s: errors %v, want one", src, errs)
		}
	}
	free := Schema{Fields: []Field{{Key: "d", Kind: DurationMs}}}
	if _, errs := free.Decode(section(t, "d: 1500us")); !slices.Equal(errs, []FieldError{{"d", errcode.FieldMalformed, "must be whole milliseconds"}}) {
		t.Errorf("1500us: errors %v, want whole milliseconds refused", errs)
	}
}

func TestDecodeNullIsAbsent(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "a", Kind: Int, Default: "3"}, {Key: "b", Kind: String}, {Key: "c", Kind: String, Required: true}}}
	vals, errs := s.Decode(section(t, "a: ~\nb: null\nc:\n"))
	if !slices.Equal(errs, []FieldError{{"c", errcode.FieldRequired, "required"}}) {
		t.Errorf("errors = %v, want c required", errs)
	}
	if n := vals.Int("a"); n != 3 {
		t.Errorf("a null value did not take the default: %d", n)
	}
	if b := vals.String("b"); b != "" {
		t.Errorf("a null string reads %q", b)
	}
	if vals, errs := s.Decode(section(t, "b: 'null'\nc: x")); len(errs) != 0 {
		t.Errorf("quoted null: %v", errs)
	} else if b := vals.String("b"); b != "null" {
		t.Errorf("quoted null read as %q", b)
	}
	withList := Schema{Fields: append(slices.Clone(s.Fields), Field{Key: "l", Kind: StringList})}
	if _, errs := withList.Decode(section(t, "c: x\nl: [~]\n")); !slices.Equal(errs, []FieldError{{"l[0]", errcode.FieldMalformed, "must be a single value"}}) {
		t.Errorf("a null list element: errors %v, want it refused", errs)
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
	s := Schema{Fields: []Field{{Key: "a", Kind: String}, {Key: "key", Kind: Secret}, {Key: "l", Kind: StringList}}}
	m := section(t, "a: &x s3cret\nkey: *x\nl: [&y b, *y]\n")
	_, errs := s.Decode(m)
	if !slices.Equal(errPaths(errs), []string{"a", "key", "l"}) {
		t.Errorf("errors = %v, want each shared value refused", errs)
	}
	if tag := valueNode(m, "a").Tag; tag == PlainTag {
		t.Error("an anchored scalar was marked, unmasking its alias")
	}
}

func TestPrefixMakesPathsAbsolute(t *testing.T) {
	got := Prefix("server", []FieldError{{"allowed_hosts[0]", errcode.FieldMalformed, "m"}, {"", errcode.FieldMalformed, "root"}, {"[2].id", errcode.FieldRange, "x"}})
	want := []FieldError{{"server.allowed_hosts[0]", errcode.FieldMalformed, "m"}, {"server", errcode.FieldMalformed, "root"}, {"server[2].id", errcode.FieldRange, "x"}}
	if !slices.Equal(got, want) {
		t.Errorf("Prefix = %v, want %v", got, want)
	}
	if got := Prefix("", []FieldError{{"a", errcode.FieldMalformed, "m"}}); got[0].Path != "a" {
		t.Errorf("empty prefix: %v", got)
	}
}
