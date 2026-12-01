package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	labelCandidate  = "candidate"
	labelOutOfModel = "out-of-model"
	upstreamTrash   = "trash-guides"
)

var (
	watchKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	stemRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*$`)
)

// notice is one entry of the proposal's notices.json, in the format of
// cplieger/ci's docs/workflows.md; ci opens, edits and closes one issue per id.
type notice struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Upstream string   `json:"upstream,omitempty"`
	From     string   `json:"from,omitempty"`
	To       string   `json:"to,omitempty"`
	Labels   []string `json:"labels"`
}

// The limits ci's scripts/community_data_refresh.py refuses a notices.json
// over: NOTICES_MAX, NOTICE_ID_MAX, TITLE_MAX, BODY_MAX and FILES_MAX.
const (
	maxNotices     = 50
	maxNoticeID    = 64
	maxTitleRunes  = 256
	maxIssueRunes  = 65536
	maxNoticeBytes = 8 << 20
)

// watcher compares each upstream between the commit patterns_gen.go records
// and its branch head, outside what the manifest imports.
type watcher struct {
	m        *manifest
	up       *upstream
	repos    map[string]string            // upstream -> owner/name
	from     map[string]string            // upstream -> recorded commit
	to       map[string]string            // upstream -> branch head
	dirs     map[string]string            // arr -> its TRaSH CF directory
	imported map[string]map[string]bool   // arr -> imported CF stems
	lists    map[string]map[string]string // arr@ref -> stem -> blob hash
	moved    map[string]moves             // arr@from..to
	logic    []logicFile
}

func newWatcher(m *manifest, up *upstream, from, to map[string]string) (*watcher, error) {
	w := &watcher{
		m: m, up: up, repos: map[string]string{}, from: from, to: to,
		dirs: map[string]string{}, imported: map[string]map[string]bool{}, logic: m.logicFiles(),
		lists: map[string]map[string]string{}, moved: map[string]moves{},
	}
	for name, u := range m.Upstreams {
		w.repos[name] = u.Repo
	}
	for i := range m.CustomFormats {
		if err := w.addFormat(&m.CustomFormats[i]); err != nil {
			return nil, err
		}
	}
	return w, nil
}

func (w *watcher) addFormat(f *formatDecl) error {
	for arr, file := range f.Files {
		d, stem := path.Dir(file.Path), strings.TrimSuffix(path.Base(file.Path), ".json")
		if prev, ok := w.dirs[arr]; ok && prev != d {
			return fmt.Errorf("%s: %s CFs sit in %s and %s; the watch lists one directory per arr", f.ID, arr, prev, d)
		}
		w.dirs[arr] = d
		if w.imported[arr] == nil {
			w.imported[arr] = map[string]bool{}
		}
		w.imported[arr][stem] = true
	}
	return nil
}

// logicFile is a C# file the manifest imports symbols from; its code
// outside them is watched.
type logicFile struct {
	upstream, path string
}

func (m *manifest) logicFiles() []logicFile {
	seen := map[logicFile]bool{}
	var files []logicFile
	for i := range m.Symbols {
		f := logicFile{m.Symbols[i].Upstream, m.Symbols[i].Path}
		if !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	slices.SortFunc(files, func(a, b logicFile) int {
		return strings.Compare(a.upstream+"/"+a.path, b.upstream+"/"+b.path)
	})
	return files
}

func logicKey(upstream, file string) string { return upstream + "-logic-" + slug(path.Base(file)) }

// watchKey is one notice identity and what it covers.
type watchKey struct {
	key      string
	upstream string
	name     string // the stem, the class key or the logic file's path
	kind     keyKind
}

type keyKind uint8

const (
	keyLogic keyKind = iota
	keyNew
	keyCandidate
	keyClass
)

// stemKey routes an unimported stem: a stem another arr imports needs a
// manifest entry, a class stem joins its digest, any other is a candidate.
func (w *watcher) stemKey(stem string) watchKey {
	for _, set := range w.imported {
		if set[stem] {
			return watchKey{key: upstreamTrash + "-new-" + stem, upstream: upstreamTrash, kind: keyNew, name: stem}
		}
	}
	for i := range w.m.Watch.Classes {
		for _, p := range w.m.Watch.Classes[i].Stems {
			if ok, _ := path.Match(p, stem); ok {
				return classKey(&w.m.Watch.Classes[i])
			}
		}
	}
	return watchKey{key: upstreamTrash + "-cf-" + stem, upstream: upstreamTrash, kind: keyCandidate, name: stem}
}

// classKey is the key of c's digest notice.
func classKey(c *classDecl) watchKey {
	return watchKey{key: upstreamTrash + "-class-" + c.Key, upstream: upstreamTrash, kind: keyClass, name: c.Key}
}

// keys lists every key with something to compare: each logic file and each
// stem at the recorded commit or the head. An imported stem's key compares
// only the arrs that do not import it.
func (w *watcher) keys(ctx context.Context) ([]watchKey, error) {
	byKey := map[string]watchKey{}
	for _, f := range w.logic {
		k := watchKey{key: logicKey(f.upstream, f.path), upstream: f.upstream, kind: keyLogic, name: f.path}
		byKey[k.key] = k
	}
	for _, ref := range []string{w.from[upstreamTrash], w.to[upstreamTrash]} {
		for _, arr := range slices.Sorted(maps.Keys(w.dirs)) {
			list, err := w.listing(ctx, arr, ref)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", w.repos[upstreamTrash], w.dirs[arr], err)
			}
			for stem := range list {
				k := w.stemKey(stem)
				byKey[k.key] = k
			}
		}
	}
	keys := slices.Collect(maps.Values(byKey))
	slices.SortFunc(keys, func(a, b watchKey) int {
		if a.kind != b.kind {
			return int(a.kind) - int(b.kind)
		}
		return strings.Compare(a.key, b.key)
	})
	return keys, nil
}

// notices reports each key whose watched content differs between the
// recorded commit and the head, at most maxNotices with the last one
// listing the rest.
func (w *watcher) notices(ctx context.Context) ([]notice, error) {
	keys, err := w.keys(ctx)
	if err != nil {
		return nil, err
	}
	out := []notice{}
	seen := map[string]string{}
	for _, k := range keys {
		from, to := w.from[k.upstream], w.to[k.upstream]
		r, err := w.report(ctx, k, from, to)
		if err != nil {
			return nil, err
		}
		if r.empty() {
			continue
		}
		n := newNotice(k, r, from, to)
		if prev, dup := seen[n.ID]; dup {
			return nil, fmt.Errorf("notices %s and %s share the id %s", prev, k.key, n.ID)
		}
		seen[n.ID] = k.key
		out = append(out, n)
	}
	return capNotices(out), nil
}

// newNotice is k's notice of r between the commits from and to.
func newNotice(k watchKey, r *report, from, to string) notice {
	return notice{ID: noticeID(k.key), Title: bounded(r.title, maxTitleRunes), Body: r.body(), Labels: r.labels, Upstream: k.upstream, From: from, To: to}
}

// capNotices keeps the first maxNotices-1 notices and lists the titles of
// the rest in one more, since ci refuses a longer list.
func capNotices(all []notice) []notice {
	if len(all) <= maxNotices {
		return all
	}
	kept, rest := all[:maxNotices-1], all[maxNotices-1:]
	var b strings.Builder
	fmt.Fprintf(&b, "These %d upstream changes are over the %d notices one refresh lists:\n\n", len(rest), maxNotices)
	for i := range rest {
		line := "- " + codeSpan(rest[i].Title) + "\n"
		if b.Len()+len(line) > maxBodyRunes-100 {
			fmt.Fprintf(&b, "\nAnd %d more.\n", len(rest)-i)
			break
		}
		b.WriteString(line)
	}
	more := notice{ID: "more", Title: fmt.Sprintf("%d more upstream changes outside the imported patterns", len(rest)), Body: b.String(), Labels: []string{labelCandidate}}
	return append(slices.Clone(kept), more)
}

// noticeID is key when ci accepts it as an id, else key's slug cut short
// with 8 hex of its hash, so two keys never share an id.
func noticeID(key string) string {
	if watchKeyRE.MatchString(key) && len(key) <= maxNoticeID {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	s := slug(key)
	if len(s) > maxNoticeID-9 {
		s = strings.TrimRight(s[:maxNoticeID-9], "-")
	}
	return s + "-" + hex.EncodeToString(sum[:4])
}

// slug lowercases s and turns each run of other characters than [a-z0-9]
// into one dash.
func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func bounded(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
