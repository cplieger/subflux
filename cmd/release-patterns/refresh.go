package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// releaseDir is internal/release's slash path in the module.
const releaseDir = "internal/release"

func runRefresh(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("refresh", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("out", "", "write the proposal to this directory, which must be empty or absent")
	root := flags.String("root", ".", "the module root")
	raw := flags.String("raw", defaultRawBase, "base URL of raw upstream files")
	api := flags.String("api", defaultAPIBase, "base URL of the GitHub REST API")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *out == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	r := refreshRun{root: *root, out: *out, up: newUpstream(*raw, *api, os.Getenv("GITHUB_TOKEN")), golden: recordLabels}
	if err := r.run(ctx, stdout); err != nil {
		fmt.Fprintln(stderr, "release-patterns refresh:", err)
		return 1
	}
	return 0
}

// refreshRun is one refresh; golden re-records labels.json in the module
// copy it is given.
type refreshRun struct {
	up        *upstream
	golden    func(ctx context.Context, module string) error
	root, out string
}

// proposal is what refresh writes, in the format of cplieger/ci's
// docs/workflows.md.
type proposal struct {
	title, body string
	changes     []namedFile // by module slash path
	notices     []notice
}

func (r *refreshRun) run(ctx context.Context, log io.Writer) error {
	if err := checkEmpty(r.out); err != nil {
		return err
	}
	dir := filepath.Join(r.root, filepath.FromSlash(releaseDir))
	m, err := loadManifest(filepath.Join(dir, manifestFile))
	if err != nil {
		return err
	}
	from, err := readRecorded(filepath.Join(dir, generated), m)
	if err != nil {
		return err
	}
	to, err := heads(ctx, m, r.up)
	if err != nil {
		return err
	}
	gen, err := buildAll(ctx, dir, m, r.up, to)
	if err != nil {
		return err
	}
	labels, err := r.regolden(ctx, &gen)
	if err != nil {
		return err
	}
	w, err := newWatcher(m, r.up, from, to)
	if err != nil {
		return err
	}
	notices, err := w.notices(ctx)
	if err != nil {
		return err
	}
	changed, err := compare(r.root, rowFiles(&gen, labels), from, to)
	if err != nil {
		return err
	}
	p := propose(m, from, to, gen.share, changed, notices)
	err = p.write(r.out)
	if err == nil {
		_, err = io.WriteString(log, p.log(m, from, to, gen.share))
	}
	return err
}

func checkEmpty(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case err == nil && len(entries) > 0:
		return fmt.Errorf("%s is not empty", dir)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return nil
}

func heads(ctx context.Context, m *manifest, up *upstream) (map[string]string, error) {
	to := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		head, err := up.head(ctx, u.Repo, u.Branch)
		if err != nil {
			return nil, err
		}
		to[name] = head
	}
	return to, nil
}

// rowFiles are the files of the subflux row in cplieger/ci's
// scripts/community_data_refresh.py, which refuses a proposal naming any
// other path.
func rowFiles(gen *outputs, labels []byte) []namedFile {
	return []namedFile{
		{releaseDir + "/" + generated, gen.gen},
		{releaseDir + "/" + upstreamFile, gen.upstream},
		{releaseDir + "/" + fixturesFile, gen.fixtures},
		{releaseDir + "/" + labelsFile, labels},
	}
}

// regolden re-records labels.json in a copy of the module holding gen, since
// TestGoldenLabels reads the regenerated table as compiled.
func (r *refreshRun) regolden(ctx context.Context, gen *outputs) ([]byte, error) {
	stage, err := os.MkdirTemp("", "subflux-refresh-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	if err := copyModule(r.root, stage); err != nil {
		return nil, err
	}
	dir := filepath.Join(stage, filepath.FromSlash(releaseDir))
	if err := gen.write(ctx, dir); err != nil {
		return nil, err
	}
	if err := r.golden(ctx, stage); err != nil {
		return nil, fmt.Errorf("re-record %s: %w", labelsFile, err)
	}
	return os.ReadFile(filepath.Join(dir, filepath.FromSlash(labelsFile)))
}

// copyModule copies root's directories and regular files to dst, leaving
// out .git and dst itself.
func copyModule(root, dst string) error {
	src, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	self := ""
	if rel, err := filepath.Rel(root, dst); err == nil && filepath.IsLocal(rel) {
		self = filepath.ToSlash(rel)
	}
	return fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		switch {
		case walkErr != nil:
			return walkErr
		case d.Name() == ".git" || p == self:
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case p == ".":
			return nil
		case d.IsDir():
			return out.MkdirAll(p, 0o750)
		case !d.Type().IsRegular():
			return nil
		}
		b, err := src.ReadFile(p)
		if err != nil {
			return err
		}
		return out.WriteFile(p, b, 0o600)
	})
}

// goldenDirective is go generate's -run pattern for internal/release's
// doc.go directive that re-records labels.json; go generate exits 0 when
// no directive matches.
const goldenDirective = "TestGoldenLabels"

// recordLabels runs the generate directive goldenDirective selects.
func recordLabels(ctx context.Context, module string) error {
	cmd := exec.CommandContext(ctx, "go", "generate", "-run", goldenDirective, "./"+releaseDir+"/")
	cmd.Dir = module
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// changedFile is a regenerated file that differs from the committed one;
// moved is whether it still differs with each recorded commit read as the
// head.
type changedFile struct {
	namedFile
	moved bool
}

// compare returns the regenerated files that differ from the committed ones.
func compare(root string, regenerated []namedFile, from, to map[string]string) ([]changedFile, error) {
	var pairs []string
	for name, c := range from {
		if c != to[name] {
			pairs = append(pairs, c, to[name])
		}
	}
	swap := strings.NewReplacer(pairs...)
	var changed []changedFile
	for _, f := range regenerated {
		committed, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.name)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if !bytes.Equal(f.data, committed) {
			changed = append(changed, changedFile{f, string(f.data) != swap.Replace(string(committed))})
		}
	}
	return changed, nil
}

// propose proposes the changed files when an import or test case moved, and
// when only the recorded commits moved but notices are listed, since merging
// the recorded commits is what retires a notice.
func propose(m *manifest, from, to map[string]string, share string, changed []changedFile, notices []notice) *proposal {
	p := &proposal{notices: notices}
	moved := slices.ContainsFunc(changed, func(f changedFile) bool { return f.moved })
	if len(changed) == 0 || !moved && len(notices) == 0 {
		return p
	}
	for _, f := range changed {
		p.changes = append(p.changes, f.namedFile)
	}
	switch {
	case slices.ContainsFunc(changed, func(f changedFile) bool { return f.moved && f.name == releaseDir+"/"+generated }):
		p.title = "feat: update the release-name patterns from upstream"
	case moved:
		p.title = "test: update the upstream release-name test cases"
	default:
		p.title = "chore: record the upstream commits the release-name notices were read at"
	}
	p.body = prBody(m, from, to, share, p.changes, moved, len(notices))
	return p
}

func prBody(m *manifest, from, to map[string]string, share string, changed []namedFile, moved bool, notices int) string {
	var b strings.Builder
	b.WriteString("Regenerates the release-name patterns at the newest upstream commits. `patterns_gen.go` records the commits it was imported at, and `go generate ./internal/release` regenerates every file at them.\n\n")
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		if from[name] == to[name] {
			fmt.Fprintf(&b, "- %s `%s` is still at `%s`.\n", u.Repo, u.Branch, from[name])
			continue
		}
		fmt.Fprintf(&b, "- %s `%s` moved from `%s` to `%s`: https://github.com/%s/compare/%s...%s\n", u.Repo, u.Branch, from[name], to[name], u.Repo, from[name], to[name])
	}
	if !moved {
		b.WriteString("\nOnly the recorded commits change: no imported pattern or upstream test case differs.\n")
	}
	names := make([]string, len(changed))
	for i, f := range changed {
		names[i] = "`" + path.Base(f.name) + "`"
	}
	fmt.Fprintf(&b, "\nChanged: %s. %s.\n", strings.Join(names, ", "), strings.TrimPrefix(share, "release-patterns: "))
	switch {
	case notices == 1:
		b.WriteString("\n1 notice lists an upstream change outside the import, as a `community-data` issue. Merging records the commits above, which closes that issue, so review it first.\n")
	case notices > 1:
		fmt.Fprintf(&b, "\n%d notices list upstream changes outside the import, one `community-data` issue each. Merging records the commits above, which closes those issues, so review them first.\n", notices)
	}
	return b.String()
}

func noticeCount(n int) string {
	if n == 1 {
		return "1 notice"
	}
	return fmt.Sprintf("%d notices", n)
}

func (p *proposal) write(dir string) error {
	paths := make([]string, 0, len(p.changes))
	for _, f := range p.changes {
		paths = append(paths, f.name)
	}
	manifest, err := json.Marshal(struct {
		Changes []string `json:"changes"`
	}{paths})
	if err != nil {
		return err
	}
	notices, err := indentJSON(p.notices)
	if err != nil {
		return err
	}
	if len(notices) > maxNoticeBytes {
		return fmt.Errorf("notices.json is %d bytes, over %d", len(notices), maxNoticeBytes)
	}
	if err := p.writeChanges(dir); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "proposal.json"), append(manifest, '\n'), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "notices.json"), notices, 0o600)
}

// writeChanges writes files/, and the title and body when a file changed.
func (p *proposal) writeChanges(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	for _, f := range p.changes {
		dest := filepath.Join(dir, "files", filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(dest, f.data, 0o600); err != nil {
			return err
		}
	}
	if len(p.changes) == 0 {
		return nil
	}
	if err := os.WriteFile(filepath.Join(dir, "title"), []byte(p.title+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "body.md"), []byte(p.body), 0o600)
}

func (p *proposal) log(m *manifest, from, to map[string]string, share string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(m.Upstreams)) {
		u := m.Upstreams[name]
		if from[name] == to[name] {
			fmt.Fprintf(&b, "%s: %s is still at %s\n", u.Repo, u.Branch, from[name])
		} else {
			fmt.Fprintf(&b, "%s: %s moved from %s to %s\n", u.Repo, u.Branch, from[name], to[name])
		}
	}
	b.WriteString(share + "\n")
	for _, f := range p.changes {
		b.WriteString("changed " + f.name + "\n")
	}
	if len(p.changes) == 0 {
		b.WriteString("no change proposed\n")
	}
	b.WriteString(noticeCount(len(p.notices)) + "\n")
	return b.String()
}
