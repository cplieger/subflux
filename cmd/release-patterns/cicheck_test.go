package main

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// checkCIAccepts fails t when ci would refuse notices as a notices.json.
func checkCIAccepts(t *testing.T, notices []notice) {
	t.Helper()
	b, err := json.Marshal(notices)
	if err != nil {
		t.Fatal(err)
	}
	if err := ciRefusal(b); err != nil {
		t.Errorf("ci refuses the notices: %v", err)
	}
}

func ciNotice() map[string]any {
	return map[string]any{
		"id": "trash-guides-cf-hfr", "title": "t", "labels": []string{"candidate", "out-of-model"},
		"upstream": "sonarr", "from": recordedP, "to": commitH,
		"body": "Quoted `@x #12 https://e.example $y$ [a](b) <b>` and ``a`b``.\n\n" +
			"**Sonarr**, `docs/a.json`:\n\n- Removed.\n\n```diff\n- @x #12 GH-12\n+ ![i](https://e.example/i.png)\n```\n",
	}
}

func ciVerdict(t *testing.T, notices ...map[string]any) error {
	t.Helper()
	b, err := json.Marshal(notices)
	if err != nil {
		t.Fatal(err)
	}
	return ciRefusal(b)
}

// TestCIRefusalFollowsCIsRules pins the helper to ci's docs/workflows.md
// rules for notices.json and for what GitHub's rendering of a body may hold.
func TestCIRefusalFollowsCIsRules(t *testing.T) {
	t.Run("accepts", func(t *testing.T) {
		for name, edit := range map[string]func(map[string]any){
			"a notice with a compare window": func(map[string]any) {},
			"a notice with no upstream":      func(n map[string]any) { delete(n, "upstream"); delete(n, "from"); delete(n, "to") },
			"an upstream with no window":     func(n map[string]any) { delete(n, "from"); delete(n, "to") },
			"no labels":                      func(n map[string]any) { n["labels"] = []string{} },
			"a tilde fence holding links":    func(n map[string]any) { n["body"] = "~~~\n@x https://e.example\n~~~" },
		} {
			t.Run(name, func(t *testing.T) {
				n := ciNotice()
				edit(n)
				if err := ciVerdict(t, n); err != nil {
					t.Errorf("refused: %v", err)
				}
			})
		}
	})
	t.Run("refuses the format", func(t *testing.T) {
		for name, edit := range map[string]func(map[string]any){
			"an unknown key":            func(n map[string]any) { n["url"] = "x" },
			"no labels key":             func(n map[string]any) { delete(n, "labels") },
			"a null body":               func(n map[string]any) { n["body"] = nil },
			"an id with a capital":      func(n map[string]any) { n["id"] = "Hfr" },
			"an id over 64 characters":  func(n map[string]any) { n["id"] = strings.Repeat("a", 65) },
			"a label outside the row":   func(n map[string]any) { n["labels"] = []string{"upstream-watch"} },
			"a label twice":             func(n map[string]any) { n["labels"] = []string{"candidate", "candidate"} },
			"an upstream outside":       func(n map[string]any) { n["upstream"] = "trash" },
			"a window with no upstream": func(n map[string]any) { delete(n, "upstream") },
			"one end of the window":     func(n map[string]any) { delete(n, "to") },
			"a short commit":            func(n map[string]any) { n["from"] = recordedP[:7] },
			"a two-line title":          func(n map[string]any) { n["title"] = "a\nb" },
			"a blank title":             func(n map[string]any) { n["title"] = " " },
			"a 257-character title":     func(n map[string]any) { n["title"] = strings.Repeat("t", 257) },
			"an issue body over 65,536": func(n map[string]any) { n["body"] = strings.Repeat("x", 65_500) },
		} {
			t.Run(name, func(t *testing.T) {
				n := ciNotice()
				edit(n)
				if err := ciVerdict(t, n); err == nil {
					t.Error("accepted")
				}
			})
		}
		t.Run("51 notices", func(t *testing.T) {
			list := make([]map[string]any, maxNotices+1)
			for i := range list {
				list[i] = ciNotice()
				list[i]["id"] = "n" + strings.Repeat("a", i)
			}
			if err := ciVerdict(t, list...); err == nil {
				t.Error("accepted")
			}
		})
		t.Run("an id twice", func(t *testing.T) {
			if err := ciVerdict(t, ciNotice(), ciNotice()); err == nil {
				t.Error("accepted")
			}
		})
	})
	t.Run("refuses a body GitHub renders with a link or a built part", func(t *testing.T) {
		for _, body := range []string{
			"see https://e.example", "see www.e.example", "mail a@b.example", "thanks @user",
			"fixes #12", "fixes GH-12", "fixes owner/repo#12", "at owner/repo@1234567", "at 1234567",
			"[a](https://e.example)", "![i](https://e.example/i.png)", `<a href="https://e.example">a</a>`,
			"<https://e.example>", "## Heading", "Heading\n---", "Heading\n===", "costs $x$",
			"```mermaid\ngraph\n```", "```geojson\n{}\n```", "~~~ topojson\n{}\n~~~", "```stl\nx\n```", "```math\nx\n```",
			"```diff\n- an unclosed block", "a `` span no run closes", "a ``` span ```` of another length",
			"see :octocat:", "an escaped \\`@x`", "an entity &#64;user",
			"`<!-- community-data id=trash-guides-cf-hfr -->`",
		} {
			t.Run(body, func(t *testing.T) {
				n := ciNotice()
				n["body"] = body
				if err := ciVerdict(t, n); err == nil {
					t.Error("accepted")
				}
			})
		}
	})
}

const hostile = "@user #12 GH-12 owner/repo#12 https://e.example www.e.example a@b.example $x$ [a](https://e.example) " +
	"![i](https://e.example/i.png) <a href=\"https://e.example\">a</a> :octocat: deadbeefcafe &#64;u \\` `` ``` " +
	"<!-- community-data id=trash-guides-cf-hfr --> <!-- community-data id=sonarr-logic-qualityparser-cs -->"

func hostileCF(id string) string {
	b, _ := json.Marshal(map[string]any{
		"trash_id": id, "name": hostile,
		"specifications": []any{map[string]any{
			"name": hostile, "implementation": hostile, "negate": false, "required": true,
			"fields": map[string]any{"value": hostile},
		}, map[string]any{
			"name": "S", "implementation": "X", "negate": false, "required": false,
			"fields": map[string]any{"min": hostile},
		}},
	})
	return string(b)
}

// TestNoticesQuoteHostileUpstreamText runs ci's check over notices whose
// upstream text holds everything ci refuses outside code.
func TestNoticesQuoteHostileUpstreamText(t *testing.T) {
	u := newWatchUpstream()
	u.atHead(trashRepo, radarrCF+"/hfr.json", hostileCF("hfr-id"))
	u.atHead(trashRepo, sonarrCF+"/hfr.json", "")
	u.atHead(trashRepo, sonarrCF+"/high-frame-rate.json", hostileCF("hfr-id"))
	u.atHead(trashRepo, radarrCF+"/dts-x.json", hostileCF("dtsx-id"))
	literal := strings.NewReplacer(`"`, `'`, `\`, ``).Replace(hostile)
	u.atHead(sonarrRp, parserPath, strings.Replace(watchParser, "return name.Trim();", "return name + \""+literal+"\";", 1))
	got := runNotices(t, u)
	want := []string{"sonarr-logic-qualityparser-cs", "trash-guides-cf-high-frame-rate", "trash-guides-cf-hfr", "trash-guides-class-audio"}
	if !maps.Equal(setOf(ids(got)), setOf(want)) {
		t.Fatalf("got %v, want %v", ids(got), want)
	}
	for i := range got {
		n := &got[i]
		t.Run(n.ID, func(t *testing.T) {
			checkCIAccepts(t, []notice{*n})
			if !strings.Contains(n.Body, "@user") || !strings.Contains(n.Body, "<! -- community-data") {
				t.Errorf("the body does not quote the upstream text:\n%s", n.Body)
			}
		})
	}
}

func setOf(s []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range s {
		out[v] = true
	}
	return out
}
