package tmdbcatalogue

import (
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/formschema"
	"go.yaml.in/yaml/v4"
)

func sectionNode(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

func TestSectionToken(t *testing.T) {
	for name, n := range map[string]*yaml.Node{
		"absent section": nil, "absent key": sectionNode(t, "{}\n"), "empty token": sectionNode(t, "tmdb_token: ''\n"),
	} {
		if c, errs := ParseConfig(n); len(errs) > 0 || c.Token() != "" {
			t.Errorf("%s: Token = %q, errors %v; want no token", name, c.Token(), errs)
		}
	}
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJhdWQiOiJ4In0.c2lnbmF0dXJl-_~+/="
	if c, errs := ParseConfig(sectionNode(t, "tmdb_token: '"+jwt+"'\n")); len(errs) > 0 || c.Token() != jwt {
		t.Errorf("Token = %q, errors %v; want %q", c.Token(), errs, jwt)
	}
	for name, tok := range map[string]string{
		"a space":        "abc def",
		"a line break":   "abc\\ndef",
		"a quote":        "abc\\\"def",
		"a non-ASCII":    "abcé",
		"padding inside": "ab=c",
		"too long":       strings.Repeat("a", maxTokenBytes+1),
	} {
		_, errs := ParseConfig(sectionNode(t, "tmdb_token: \""+tok+"\"\n"))
		if len(errs) != 1 || errs[0].Path != SectionKey+"."+fieldToken || strings.Contains(errs[0].Message, tok) {
			t.Errorf("%s: errors %v; want one at %s.%s that does not repeat the token", name, errs, SectionKey, fieldToken)
		}
	}
	if c, errs := ParseConfig(sectionNode(t, "tmdb_token: "+strings.Repeat("a", maxTokenBytes)+"\n")); len(errs) > 0 || len(c.Token()) != maxTokenBytes {
		t.Errorf("a token of %d bytes: errors %v; want it accepted", maxTokenBytes, errs)
	}
	_, errs := ParseConfig(sectionNode(t, "tmdb_key: x\n"))
	if !slices.ContainsFunc(errs, func(e formschema.FieldError) bool { return e.Path == SectionKey+".tmdb_key" }) {
		t.Errorf("an unknown key: errors %v; want it refused", errs)
	}
	if f := Schema.Fields; len(f) != 1 || f[0].Kind != formschema.Secret || f[0].Required || f[0].Default != "" {
		t.Errorf("Schema = %+v, want one optional Secret with no default: no token ships with subflux", f)
	}
}
