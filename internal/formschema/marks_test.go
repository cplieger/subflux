package formschema

import (
	"maps"
	"testing"
)

func TestMarkPlainThenNodeDecodeFails(t *testing.T) {
	n := section(t, "true")
	MarkPlain(n)
	var b bool
	if err := n.Decode(&b); err == nil {
		t.Fatal("node.Decode read a !plain scalar as a bool; a hand-walked section may then mark before reading")
	}
	m := section(t, "a: [x, {b: 1}]\nc: d\n")
	MarkPlain(m)
	for _, s := range []string{"x", "1", "d"} {
		if !hasMarkedScalar(m, s) {
			t.Errorf("scalar %q beneath the node is unmarked", s)
		}
	}
}

func TestDecodeReadsMarkedScalars(t *testing.T) {
	s := Schema{Fields: []Field{
		{Key: "on", Kind: Bool},
		{Key: "k", Kind: String, Default: "7"},
		{Key: "s", Kind: String},
	}}
	m := section(t, "on: true\nk: ~\ns: !!str ~\n")
	first, errs := s.Decode(m)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if first.String("k") != "7" || first.String("s") != "~" {
		t.Fatalf("first decode: k %q, s %q; want the default 7 and the string ~", first.String("k"), first.String("s"))
	}
	again, errs := s.Decode(m)
	if len(errs) != 0 || !maps.Equal(first, again) {
		t.Errorf("decoding the marked node: %v, %v; want %v", again, errs, first)
	}
}

func TestDecodeMarksNonSecretOnly(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "key", Kind: Secret}, {Key: "url", Kind: String}, {Key: "n", Kind: Bool}, {Key: "bad", Kind: Bool}}}
	m := section(t, "key: s3cret\nurl: http://x\nn: true\nbad: [1]\nother: leaked\n")
	if _, errs := s.Decode(m); len(errs) != 2 {
		t.Fatalf("errors = %v, want bad and other", errs)
	}
	if valueNode(m, "key").Tag == PlainTag {
		t.Error("the Secret scalar was marked")
	}
	for _, k := range []string{"url", "n"} {
		if valueNode(m, k).Tag != PlainTag {
			t.Errorf("%s is unmarked although another field failed", k)
		}
	}
	if valueNode(m, "bad").Content[0].Tag == PlainTag {
		t.Error("a value of the wrong shape was marked")
	}
	if valueNode(m, "other").Tag == PlainTag {
		t.Error("an unknown key's value was marked")
	}
}
