package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ciRefusal is why cplieger/ci's community data refresh refuses the
// notices.json raw, nil when it accepts it. The format and limits follow
// read_notices and read_notice in ci's scripts/community_data_refresh.py.
// ci judges links by GitHub's rendering (check_renders), which a test cannot
// reach, so ciRenderRefusal holds the body to a stricter rule.
func ciRefusal(raw []byte) error {
	if len(raw) > maxNoticeBytes {
		return fmt.Errorf("notices.json is %d bytes, over %d", len(raw), maxNoticeBytes)
	}
	var doc []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("notices.json holds no list of notice objects: %w", err)
	}
	if len(doc) > maxNotices {
		return fmt.Errorf("notices.json holds %d notices, over %d", len(doc), maxNotices)
	}
	seen := map[string]bool{}
	for i, entry := range doc {
		id, err := ciNoticeRefusal(entry)
		if err != nil {
			return fmt.Errorf("notice %d: %w", i, err)
		}
		if seen[id] {
			return fmt.Errorf("notice %q is listed twice", id)
		}
		seen[id] = true
	}
	return nil
}

var (
	ciNoticeKeys  = []string{"id", "title", "body", "labels", "upstream", "from", "to"}
	ciNoticeNeeds = []string{"id", "title", "body", "labels"}
	ciIDRE        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	ciSHARE       = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func ciNoticeRefusal(entry map[string]json.RawMessage) (string, error) {
	for key := range entry {
		if !slices.Contains(ciNoticeKeys, key) {
			return "", fmt.Errorf("unknown key %q", key)
		}
	}
	for _, key := range ciNoticeNeeds {
		if raw, ok := entry[key]; !ok || string(raw) == "null" {
			return "", fmt.Errorf("lacks %s", key)
		}
	}
	var id, title, body string
	var labels []string
	for key, v := range map[string]any{"id": &id, "title": &title, "body": &body, "labels": &labels} {
		if err := json.Unmarshal(entry[key], v); err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
	}
	if len(id) > maxNoticeID || !ciIDRE.MatchString(id) {
		return "", fmt.Errorf("%q is not a notice id", id)
	}
	for i, l := range labels {
		if !slices.Contains(ciRow.labels, l) || slices.Contains(labels[:i], l) {
			return id, fmt.Errorf("label %q is not a row label or is repeated", l)
		}
	}
	link, err := ciCompareLink(entry)
	if err != nil {
		return id, err
	}
	if strings.TrimSpace(title) == "" || strings.ContainsAny(title, "\r\n") || utf8.RuneCountInString(title) > maxTitleRunes {
		return id, fmt.Errorf("title %q is not one line of at most %d characters", title, maxTitleRunes)
	}
	mark := "<!-- community-data id=" + id + " -->"
	parts := slices.DeleteFunc([]string{link, strings.TrimRightFunc(body, unicode.IsSpace), mark}, func(s string) bool { return s == "" })
	if n := utf8.RuneCountInString(strings.Join(parts, "\n\n") + "\n"); n > maxIssueRunes {
		return id, fmt.Errorf("the issue body is %d characters, over %d", n, maxIssueRunes)
	}
	if strings.Contains(body, mark) {
		return id, errors.New("the body holds the marker, which GitHub shows as text")
	}
	return id, ciRenderRefusal(body)
}

// ciCompareLink is the line ci writes above the body, "" for a notice with
// no from and to.
func ciCompareLink(entry map[string]json.RawMessage) (string, error) {
	var upstream, from, to *string
	for key, v := range map[string]**string{"upstream": &upstream, "from": &from, "to": &to} {
		if raw, ok := entry[key]; ok {
			if err := json.Unmarshal(raw, v); err != nil || *v == nil {
				return "", fmt.Errorf("%s is not text", key)
			}
		}
	}
	if upstream != nil {
		if _, ok := ciRow.upstreams[*upstream]; !ok {
			return "", fmt.Errorf("upstream %q is not a row upstream", *upstream)
		}
	}
	if from == nil && to == nil {
		return "", nil
	}
	if upstream == nil {
		return "", errors.New("from and to need an upstream")
	}
	if from == nil || to == nil || !ciSHARE.MatchString(*from) || !ciSHARE.MatchString(*to) {
		return "", errors.New("from and to are not two 40-hex commits")
	}
	return "Upstream change: " + ciRow.upstreams[*upstream] + "/compare/" + *from + "..." + *to, nil
}

var (
	ciFenceRE = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	// ciBuilt are the fence languages GitHub's page builds in the browser.
	ciBuilt = []string{"math", "mermaid", "geojson", "topojson", "stl"}
	// ciTextRules is what text outside code must not hold: anything GitHub
	// could render as a URL, a heading (whose anchor is a link), math, raw
	// HTML, an entity or an escape that changes how the line parses.
	ciTextRules = []struct {
		re  *regexp.Regexp
		why string
	}{
		{regexp.MustCompile(`(?i)://|www\.|mailto:|xmpp:`), "a URL"},
		{regexp.MustCompile(`@`), "an @name or an email address"},
		{regexp.MustCompile(`#`), "a reference or a heading"},
		{regexp.MustCompile(`(?i)\bgh-[0-9]`), "a GH- reference"},
		{regexp.MustCompile(`[\[\]]`), "a link or an image"},
		{regexp.MustCompile(`[<>]`), "raw HTML, an autolink or a quote"},
		{regexp.MustCompile(`\$`), "math"},
		{regexp.MustCompile(`[\\&]`), "an escape or an entity"},
		{regexp.MustCompile(`:[A-Za-z0-9_+-]+:`), "an emoji, which can render as an image"},
		{regexp.MustCompile(`(?i)\b[0-9a-f]{7,40}\b`), "a word GitHub can link as a commit"},
	}
	ciUnderlineRE = regexp.MustCompile(`^ {0,3}(=+|-+) *$`)
)

// ciRenderRefusal is why GitHub could render body with a URL, math, a
// diagram or an open fence, nil when only code holds such text.
func ciRenderRefusal(body string) error {
	var fence string
	for i, line := range strings.Split(body, "\n") {
		if fence != "" {
			if m := ciFenceRE.FindStringSubmatch(line); m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			continue
		}
		if m := ciFenceRE.FindStringSubmatch(line); m != nil {
			info := strings.Fields(strings.ToLower(m[2]))
			if m[1][0] == '`' && strings.Contains(m[2], "`") {
				return fmt.Errorf("line %d: a backtick fence whose info holds a backtick", i+1)
			}
			if len(info) > 0 && slices.Contains(ciBuilt, info[0]) {
				return fmt.Errorf("line %d: a %s block, which the page builds", i+1, info[0])
			}
			fence = m[1]
			continue
		}
		if ciUnderlineRE.MatchString(line) {
			return fmt.Errorf("line %d: a heading underline", i+1)
		}
		text, err := outsideSpans(line)
		if err != nil {
			return fmt.Errorf("line %d: %w", i+1, err)
		}
		for _, r := range ciTextRules {
			if r.re.MatchString(text) {
				return fmt.Errorf("line %d holds %s outside code: %q", i+1, r.why, line)
			}
		}
	}
	if fence != "" {
		return errors.New("a code block the body never closes")
	}
	return nil
}

// outsideSpans is line with each code span blanked. A run of backticks that
// no run of the same length closes on the line is refused, so the spans
// found here are the ones CommonMark finds in the paragraph.
func outsideSpans(line string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			out.WriteByte(line[i])
			i++
			continue
		}
		n := backtickRun(line, i)
		end := -1
		for j := i + n; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			m := backtickRun(line, j)
			if m == n {
				end = j
				break
			}
			j += m
		}
		if end < 0 {
			return "", fmt.Errorf("a run of %d backticks no span closes: %q", n, line)
		}
		out.WriteByte(' ')
		i = end + n
	}
	return out.String(), nil
}

func backtickRun(s string, i int) int {
	n := 0
	for i+n < len(s) && s[i+n] == '`' {
		n++
	}
	return n
}
