package language

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// formatVersion counts the changes to any tag's canonical text: a langtag or x/text
// bump that respells one, a fold rule, a language entering or leaving
// MultiScript. The store compares tags by their text, so each needs a step in
// statedb that respells what is stored.
const formatVersion = 3

// formatRecord is what formatVersion pins over corpus: the sorted language
// subtags of corpus's tags for which multi holds, then each corpus entry with
// parse's text ("!" when refused, the entry alone when the text is itself).
func formatRecord(corpus []string, parse func(string) (Tag, bool), multi func(Tag) bool) []byte {
	entries := slices.Sorted(slices.Values(corpus))
	entries = slices.Compact(entries)
	var b bytes.Buffer
	b.WriteString("[multiscript]\n")
	seen := map[string]bool{}
	var subtags []string
	for _, x := range entries {
		t, ok := parse(x)
		if !ok || t == (Tag{}) {
			continue
		}
		if s := subtag(t.t); !seen[s] {
			seen[s] = true
			subtags = append(subtags, s)
		}
	}
	slices.Sort(subtags)
	for _, s := range subtags {
		if t, ok := parse(s); ok && multi(t) {
			b.WriteString(s + "\n")
		}
	}
	b.WriteString("[text]\n")
	for _, x := range entries {
		b.WriteString(x)
		switch t, ok := parse(x); {
		case !ok:
			b.WriteString("\t!")
		case t.String() != x:
			b.WriteString("\t" + t.String())
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}

var formatFoldExamples = []string{
	"ku-IQ", "sr-ME", "zh-MY", "kmr-IQ", "zsm-CC", "uzn-AF", "zh-CN", "zh-Hans-CN",
	"zh-TW", "zh-Hant-TW", "zh-HK", "cmn-Hant", "zh-SG", "cmn-MY", "sr",
}

// formatAliasExamples are alias, variant and malformed-region inputs from
// langtag's docs/migrating.md that no generated axis reaches, since none
// states a variant.
var formatAliasExamples = []string{
	"sgn-Latn-US", "sgn-Cyrl-GB", "hy-arevmda", "hy-AM-arevmda", "aa-saaho", "aa-ET-saaho",
	"no-bokmal", "no-nynorsk", "no-NO-bokmal", "sv-aaland", "mo-aaland", "ja-hepburn",
	"ja-Latn-hepburn", "es-valencia", "zh-pinyin", "grc-polyton", "sl-1994", "pt-PT-abl1943",
	"en-USA", "en-Latn-USA", "i-default", "de-DEU", "fr-1996", "en-1234", "art-lojban-x-foo",
}

// formatScripts are the scripts langtag's census names as lost by x/text's
// compact core.
var formatScripts = []string{"Zmth", "Zzzz"}

// formatCorpus is built from langtag's public surface only: every two- and
// three-letter primary subtag Parse accepts, each joined to formatScripts,
// every region spelling Parse accepts joined to sgn (the one primary whose
// region names another language) and to each primary that is MultiScript
// (so every region row is reached), every read exception key, every Names
// tag, the fold examples and the alias examples.
func formatCorpus() []string {
	var regions []string
	for a := byte('A'); a <= 'Z'; a++ {
		for b := byte('A'); b <= 'Z'; b++ {
			regions = append(regions, string([]byte{a, b}))
		}
	}
	for n := range 1000 {
		regions = append(regions, string([]byte{byte('0' + n/100), byte('0' + n/10%10), byte('0' + n%10)}))
	}
	var out []string
	for _, x := range primaryCandidates() {
		t, ok := Parse(x)
		if !ok {
			continue
		}
		out = append(out, x)
		for _, sc := range formatScripts {
			out = append(out, x+"-"+sc)
		}
		if !t.t.MultiScript() && x != "sgn" {
			continue
		}
		for _, r := range regions {
			if _, ok := Parse(x + "-" + r); ok {
				out = append(out, x+"-"+r)
			}
		}
	}
	for k := range readExceptions {
		out = append(out, k)
	}
	for _, n := range Names() {
		out = append(out, n.Tag.String())
	}
	return slices.Concat(out, formatFoldExamples, formatAliasExamples)
}

// primaryCandidates are every two- and three-letter lowercase string, so
// every primary subtag langtag accepts is among them.
func primaryCandidates() []string {
	out := make([]string, 0, 26*26+26*26*26)
	for a := byte('a'); a <= 'z'; a++ {
		for b := byte('a'); b <= 'z'; b++ {
			out = append(out, string([]byte{a, b}))
			for c := byte('a'); c <= 'z'; c++ {
				out = append(out, string([]byte{a, b, c}))
			}
		}
	}
	return out
}

func multiScript(t Tag) bool { return t.t.MultiScript() }

func recordHalves(t *testing.T, record []byte) (set, text string) {
	t.Helper()
	s := string(record)
	i := strings.Index(s, "[text]\n")
	if !strings.HasPrefix(s, "[multiscript]\n") || i < 0 {
		t.Fatalf("record lacks its two halves:\n%.200s", s)
	}
	return s[:i], s[i:]
}

func TestFormatComparatorCatchesRespelling(t *testing.T) {
	corpus := append(formatCorpus(), "pt-MO")
	set, text := recordHalves(t, formatRecord(corpus, Parse, multiScript))
	t.Run("pt gaining a pt_MO Hant row", func(t *testing.T) {
		ptMO := Tag{mustParse(t, "pt-Hant-MO").t}
		parse := func(raw string) (Tag, bool) {
			if raw == "pt-MO" {
				return ptMO, true
			}
			return Parse(raw)
		}
		multi := func(tag Tag) bool { return tag.t.Language() == "pt" || multiScript(tag) }
		gotSet, gotText := recordHalves(t, formatRecord(corpus, parse, multi))
		if gotSet == set {
			t.Error("the multiscript half did not change when pt became MultiScript")
		}
		if gotText == text {
			t.Error("the text half did not change when pt-MO read pt-Hant-MO")
		}
	})
	t.Run("az-IR respelled", func(t *testing.T) {
		parse := func(raw string) (Tag, bool) {
			if raw == "az-IR" {
				return mustParse(t, "az-Latn-IR"), true
			}
			return Parse(raw)
		}
		gotSet, gotText := recordHalves(t, formatRecord(corpus, parse, multiScript))
		if gotSet != set {
			t.Error("the multiscript half changed though no language's MultiScript did")
		}
		if gotText == text {
			t.Error("the text half did not change when az-IR's text did")
		}
	})
	t.Run("sgn-US no longer the sign language", func(t *testing.T) {
		sgn := mustParse(t, "sgn")
		parse := func(raw string) (Tag, bool) {
			if raw == "sgn-US" {
				return sgn, true
			}
			return Parse(raw)
		}
		gotSet, gotText := recordHalves(t, formatRecord(corpus, parse, multiScript))
		if gotSet != set {
			t.Error("the multiscript half changed though no language's MultiScript did")
		}
		if gotText == text {
			t.Error("the text half did not change when sgn-US's text did")
		}
	})
}

// TestFormatGoldenCoversLangtagRespellings reads inputs langtag
// v3.3.0-dev.1 and v3.3.0-dev.12 respelled, and inputs only
// formatAliasExamples holds, from the current golden, so a golden
// regenerated from a corpus that drops one of them fails here.
func TestFormatGoldenCoversLangtagRespellings(t *testing.T) {
	golden, err := os.ReadFile(formatGoldenPath(formatVersion))
	if err != nil {
		t.Fatalf("%v: %s", err, formatRegenerate)
	}
	_, record := stripHeader(golden)
	_, text := recordHalves(t, record)
	read := map[string]string{}
	for line := range strings.Lines(strings.TrimPrefix(text, "[text]\n")) {
		in, out, found := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !found {
			out = in
		}
		read[in] = out
	}
	for in, want := range map[string]string{
		"sgn-US": "ase", "sgn-GB": "bfi", "sgn-Latn-US": "ase-Latn",
		"sv-Zmth": "sv-Zmth", "ozm-Zzzz": "ozm-Zzzz",
		"hy-AM-arevmda": "hyw-AM", "no-NO-bokmal": "nb-NO",
		"ja-hepburn": "!", "en-USA": "!", "i-default": "!",
		"sv-aaland": "sv-AX", "en-1234": "en", "aa-ET-saaho": "ssy-ET",
		"fr-1996": "!", "de-DEU": "!", "en-Latn-USA": "!",
		"bh": "bih", "bih": "bih", "dek": "sqm", "mrd": "mgp", "nte": "eko",
		"shl": "mrh", "yol": "enm", "mo": "ro", "mol": "ro",
	} {
		got, ok := read[in]
		if !ok {
			t.Errorf("%s is not in %s's corpus", in, formatGoldenPath(formatVersion))
		} else if got != want {
			t.Errorf("%s reads %q in the golden; want %q", in, got, want)
		}
	}
}

func formatGoldenPath(v uint16) string {
	return filepath.Join("testdata", fmt.Sprintf("format-v%d.golden", v))
}

const formatRegenerate = "write a step in statedb that respells the stored tags, bump formatVersion, then run UPDATE_GOLDEN=1 go test -run TestFormatGolden ./internal/language/"

// formatModules lists the langtag and x/text versions this test binary links,
// written into a golden's header as information and never compared.
func formatModules() string {
	var b strings.Builder
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == "github.com/cplieger/langtag/v3" || d.Path == "golang.org/x/text" {
				fmt.Fprintf(&b, "# %s %s\n", d.Path, d.Version)
			}
		}
	}
	return b.String()
}

// writeFormatGolden creates path once; a version's golden is never rewritten,
// since a changed record means stored tags changed spelling.
func writeFormatGolden(path string, record []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s exists and is never rewritten: %s", path, formatRegenerate)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(slices.Concat([]byte(formatModules()), record))
	return errors.Join(err, f.Close())
}

func TestFormatGoldenImmutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "format-v1.golden")
	if err := writeFormatGolden(path, []byte("first\n")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	err := writeFormatGolden(path, []byte("second\n"))
	if err == nil || !strings.Contains(err.Error(), "bump formatVersion") {
		t.Errorf("rewriting an existing golden = %v; want a refusal telling the editor to bump formatVersion", err)
	}
	if got, _ := os.ReadFile(path); !bytes.HasSuffix(got, []byte("first\n")) {
		t.Errorf("the refused write changed the golden to %q", got)
	}
}

func stripHeader(golden []byte) (header string, record []byte) {
	for bytes.HasPrefix(golden, []byte("#")) {
		line, rest, _ := bytes.Cut(golden, []byte("\n"))
		header += string(line) + "\n"
		golden = rest
	}
	return header, golden
}

func TestFormatGolden(t *testing.T) {
	record := formatRecord(formatCorpus(), Parse, multiScript)
	path := formatGoldenPath(formatVersion)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := writeFormatGolden(path, record); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: %s", err, formatRegenerate)
	}
	header, want := stripHeader(golden)
	if !bytes.Equal(record, want) {
		t.Errorf("tag spellings differ from %s, so stored tags would change meaning: %s\ngolden built with:\n%sthis build links:\n%s%s",
			path, formatRegenerate, header, formatModules(), firstDiff(want, record))
	}
}

func firstDiff(want, got []byte) string {
	w, g := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			return fmt.Sprintf("first difference at line %d: golden %q, now %q", i+1, w[i], g[i])
		}
	}
	return fmt.Sprintf("golden has %d lines, now %d", len(w), len(g))
}
