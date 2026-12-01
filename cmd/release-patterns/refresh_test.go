package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// refreshModule is a module root whose internal/release is f's package
// directory, generated at the recorded commits, with labels.json recorded
// by fakeGolden.
type refreshModule struct {
	f         *fixture
	goldenErr error // what the golden run fails with, when set
	root      string
	modules   []string // the module each golden run recorded in
}

func newRefreshModule(t *testing.T) *refreshModule {
	t.Helper()
	m := &refreshModule{f: newFixture(t), root: t.TempDir()}
	m.f.dir = filepath.Join(m.root, filepath.FromSlash(releaseDir))
	if err := os.MkdirAll(m.f.dir, 0o750); err != nil {
		t.Fatal(err)
	}
	m.f.write(t)
	if code, stderr := m.f.generate(t); code != 0 {
		t.Fatalf("generate: exit %d: %s", code, stderr)
	}
	if err := fakeGolden(t.Context(), m.root); err != nil {
		t.Fatal(err)
	}
	return m
}

// fakeGolden records labels.json as a digest of the snapshots it reads, so
// labels move with the imported patterns and test cases and not with the
// recorded commits.
func fakeGolden(_ context.Context, module string) error {
	dir := filepath.Join(module, filepath.FromSlash(releaseDir))
	var sums []string
	for _, name := range []string{upstreamFile, fixturesFile} {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		sums = append(sums, hex.EncodeToString(sum[:]))
	}
	return os.WriteFile(filepath.Join(dir, filepath.FromSlash(labelsFile)), []byte(strings.Join(sums, "\n")+"\n"), 0o600)
}

// refresh runs refresh into a fresh out directory and returns it.
func (m *refreshModule) refresh(t *testing.T, token string) (string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "proposal")
	return out, m.refreshInto(t, out, token)
}

func (m *refreshModule) refreshInto(t *testing.T, out, token string) error {
	t.Helper()
	srv := m.f.serve(t)
	r := refreshRun{
		root: m.root, out: out, up: newUpstream(srv.URL+"/raw", srv.URL+"/api", token),
		golden: func(ctx context.Context, module string) error {
			m.modules = append(m.modules, module)
			if m.goldenErr != nil {
				return m.goldenErr
			}
			return fakeGolden(ctx, module)
		},
	}
	return r.run(t.Context(), &bytes.Buffer{})
}

func readProposal(t *testing.T, out string) (changes []string, notices []notice) {
	t.Helper()
	var doc struct{ Changes []string }
	readJSONFile(t, filepath.Join(out, "proposal.json"), &doc)
	name := filepath.Join(out, "notices.json")
	readJSONFile(t, name, &notices)
	if err := ciRefusal([]byte(readText(t, name))); err != nil {
		t.Errorf("ci refuses notices.json: %v", err)
	}
	return doc.Changes, notices
}

func readJSONFile(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func readText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// proposalFiles lists the slash paths under out/files.
func proposalFiles(t *testing.T, out string) []string {
	t.Helper()
	var paths []string
	for name := range snapshot(t, filepath.Join(out, "files")) {
		rel, err := filepath.Rel(filepath.Join(out, "files"), name)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	slices.Sort(paths)
	return paths
}

func TestRefreshProposesNothingWhenOnlyTheCommitsMove(t *testing.T) {
	m := newRefreshModule(t)
	before := snapshot(t, m.root)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("an empty proposal and notice list", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "proposal.json")); got != "{\"changes\":[]}\n" {
			t.Errorf("proposal.json %q", got)
		}
		if got := readText(t, filepath.Join(out, "notices.json")); got != "[]\n" {
			t.Errorf("notices.json %q", got)
		}
	})
	t.Run("no files, title or body", func(t *testing.T) {
		for _, name := range []string{"files", "title", "body.md"} {
			if _, err := os.Stat(filepath.Join(out, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("the module is left as it was", func(t *testing.T) {
		if !maps.Equal(snapshot(t, m.root), before) {
			t.Error("refresh wrote the module")
		}
	})
}

func TestRefreshProposesAPatternChange(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[trashRepo+"/"+cfPath] = strings.Replace(fixtureCF, `amazon(hd)?`, `amazon(hd|uhd)?`, 1)
	before := snapshot(t, m.root)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	want := []string{"internal/release/patterns_gen.go", "internal/release/testdata/upstream.json", "internal/release/testdata/golden/labels.json"}
	if !slices.Equal(changes, want) {
		t.Fatalf("changes %v, want %v", changes, want)
	}
	t.Run("files holds exactly the listed paths", func(t *testing.T) {
		if got := proposalFiles(t, out); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("files %v", got)
		}
	})
	t.Run("the table holds the head's pattern and records the heads", func(t *testing.T) {
		gen := readText(t, filepath.Join(out, "files", "internal", "release", generated))
		if !strings.Contains(gen, `amazon(hd|uhd)?`) || !strings.Contains(gen, "//   - "+trashRepo+" "+fixtureHead+"\n") || !strings.Contains(gen, "//   - "+fixtureRepo+" "+fixtureHead+"\n") {
			t.Errorf("patterns_gen.go:\n%s", gen)
		}
	})
	t.Run("labels are recorded in a module copy holding the new table", func(t *testing.T) {
		if len(m.modules) != 1 || m.modules[0] == m.root {
			t.Fatalf("golden ran in %v", m.modules)
		}
		labels := readText(t, filepath.Join(out, "files", "internal", "release", "testdata", "golden", "labels.json"))
		if labels == readText(t, filepath.Join(m.f.dir, filepath.FromSlash(labelsFile))) {
			t.Error("labels.json did not move with the pattern")
		}
	})
	t.Run("a feat title and a body naming the compare", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "feat: update the release-name patterns from upstream\n" {
			t.Errorf("title %q", got)
		}
		body := readText(t, filepath.Join(out, "body.md"))
		if !strings.Contains(body, "https://github.com/"+trashRepo+"/compare/"+fixtureRecorded+"..."+fixtureHead) {
			t.Errorf("body:\n%s", body)
		}
	})
	t.Run("no notice", func(t *testing.T) {
		if len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
	t.Run("the module is left as it was", func(t *testing.T) {
		if !maps.Equal(snapshot(t, m.root), before) {
			t.Error("refresh wrote the module")
		}
	})
}

func TestRefreshProposesTheCommitsWhenNoticesAreListed(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "    }\n}\n", "        public static void Reset() { }\n    }\n}\n", 1)
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	if want := []string{"internal/release/patterns_gen.go"}; !slices.Equal(changes, want) {
		t.Fatalf("changes %v, want %v", changes, want)
	}
	t.Run("the logic notice", func(t *testing.T) {
		if len(notices) != 1 {
			t.Fatalf("notices %v", ids(notices))
		}
		n := notices[0]
		if n.ID != "sonarr-logic-qualityparser-cs" || n.Upstream != "sonarr" || n.From != fixtureRecorded || n.To != fixtureHead {
			t.Errorf("got %+v", n)
		}
	})
	t.Run("a chore title and a body saying the merge closes the notices", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "chore: record the upstream commits the release-name notices were read at\n" {
			t.Errorf("title %q", got)
		}
		body := readText(t, filepath.Join(out, "body.md"))
		if !strings.Contains(body, "\n1 notice lists an upstream change outside the import, as a `community-data` issue.") || !strings.Contains(body, "Only the recorded commits change") {
			t.Errorf("body:\n%s", body)
		}
	})
}

func TestRefreshProposesATestCaseChange(t *testing.T) {
	m := newRefreshModule(t)
	m.f.atHead[fixtureRepo+"/"+fixtureTest] = strings.Replace(fixtureTests, "        [TestCase(\"Show.S01E01.WEB-DL\", false)]\n",
		"        [TestCase(\"Show.S01E01.WEB-DL\", false)]\n        [TestCase(\"Show.S01E02.WEBDL\", false)]\n", 1)
	committed := readText(t, filepath.Join(m.f.dir, generated))
	out, err := m.refresh(t, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, notices := readProposal(t, out)
	if !slices.Contains(changes, "internal/release/testdata/golden/fixtures.json") {
		t.Fatalf("changes %v, want fixtures.json among them", changes)
	}
	t.Run("the table moves only by its recorded commits", func(t *testing.T) {
		gen := readText(t, filepath.Join(out, "files", "internal", "release", generated))
		if gen != strings.ReplaceAll(committed, fixtureRecorded, fixtureHead) {
			t.Errorf("patterns_gen.go:\n%s", gen)
		}
	})
	t.Run("a test title and a body naming no commit-only change", func(t *testing.T) {
		if got := readText(t, filepath.Join(out, "title")); got != "test: update the upstream release-name test cases\n" {
			t.Errorf("title %q", got)
		}
		if body := readText(t, filepath.Join(out, "body.md")); strings.Contains(body, "Only the recorded commits change") {
			t.Errorf("body:\n%s", body)
		}
	})
	t.Run("no notice", func(t *testing.T) {
		if len(notices) != 0 {
			t.Errorf("notices %v", ids(notices))
		}
	})
}

func TestRefreshRefuses(t *testing.T) {
	t.Run("an out directory with files", func(t *testing.T) {
		m := newRefreshModule(t)
		out := t.TempDir()
		if err := os.WriteFile(filepath.Join(out, "x"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.refreshInto(t, out, ""); err == nil || !strings.Contains(err.Error(), "is not empty") {
			t.Errorf("got %v", err)
		}
	})
	for _, c := range []struct {
		name   string
		change func(*refreshModule)
		want   string
	}{
		{"an import refused at the head", func(m *refreshModule) {
			m.f.atHead[fixtureRepo+"/"+parserPath] = strings.Replace(fixtureParser, "SourceRegex", "SourceRegexV2", 1)
		}, "SourceRegex: renamed or removed"},
		{"a head that is not a commit", func(m *refreshModule) { m.f.heads[trashRepo] = "" }, "is not a 40-hex commit"},
		{"labels that cannot be recorded", func(m *refreshModule) { m.goldenErr = errors.New("exit status 1") }, "re-record testdata/golden/labels.json: exit status 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newRefreshModule(t)
			c.change(m)
			out, err := m.refresh(t, "")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("out: %v, want nothing written", err)
			}
		})
	}
}

func TestRefreshTokenReachesTheAPIOnly(t *testing.T) {
	m := newRefreshModule(t)
	m.f.apiAuth, m.f.rawAuth = nil, nil
	if _, err := m.refresh(t, "s3cret"); err != nil {
		t.Fatal(err)
	}
	for _, h := range m.f.apiAuth {
		if h != "Bearer s3cret" {
			t.Errorf("API request with Authorization %q", h)
		}
	}
	for _, h := range m.f.rawAuth {
		if h != "" {
			t.Errorf("raw request with Authorization %q", h)
		}
	}
	if len(m.f.apiAuth) == 0 || len(m.f.rawAuth) == 0 {
		t.Errorf("api %d, raw %d requests", len(m.f.apiAuth), len(m.f.rawAuth))
	}
}

// ciRow is the subflux row of REPOS in cplieger/ci's
// scripts/community_data_refresh.py.
var ciRow = struct {
	paths     []string
	upstreams map[string]string
	labels    []string
}{
	paths: []string{
		"internal/release/patterns_gen.go",
		"internal/release/testdata/upstream.json",
		"internal/release/testdata/golden/fixtures.json",
		"internal/release/testdata/golden/labels.json",
	},
	upstreams: map[string]string{
		"trash-guides": "https://github.com/TRaSH-Guides/Guides",
		"sonarr":       "https://github.com/Sonarr/Sonarr",
		"radarr":       "https://github.com/Radarr/Radarr",
	},
	labels: []string{"candidate", "out-of-model"},
}

func TestRefreshMatchesCIsRow(t *testing.T) {
	t.Run("the proposed paths are the row's", func(t *testing.T) {
		var got []string
		for _, f := range rowFiles(&outputs{}, nil) {
			got = append(got, f.name)
		}
		if !slices.Equal(got, ciRow.paths) {
			t.Errorf("got %v, want %v", got, ciRow.paths)
		}
	})
	t.Run("each manifest upstream is the row's upstream of that name", func(t *testing.T) {
		m, err := loadManifest(filepath.Join("..", "..", releaseDir, manifestFile))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for name, u := range m.Upstreams {
			got[name] = "https://github.com/" + u.Repo
		}
		if !maps.Equal(got, ciRow.upstreams) {
			t.Errorf("got %v, want %v", got, ciRow.upstreams)
		}
	})
	t.Run("ci accepts each watch class's digest notice", func(t *testing.T) {
		m, err := loadManifest(filepath.Join("..", "..", releaseDir, manifestFile))
		if err != nil {
			t.Fatal(err)
		}
		w, err := newWatcher(m, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := range m.Watch.Classes {
			k := classKey(&m.Watch.Classes[i])
			t.Run(k.name, func(t *testing.T) {
				checkCIAccepts(t, []notice{newNotice(k, w.cfHeader(k), recordedP, commitH)})
			})
		}
	})
	t.Run("the notice labels are the row's", func(t *testing.T) {
		if got := []string{labelCandidate, labelOutOfModel}; !slices.Equal(got, ciRow.labels) {
			t.Errorf("got %v, want %v", got, ciRow.labels)
		}
	})
}

func TestCopyModuleLeavesOutGit(t *testing.T) {
	root, dst := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{"go.mod": "module x\n", ".git/HEAD": "ref\n", "a/b.go": "package a\n"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyModule(root, dst); err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range snapshot(t, dst) {
		rel, _ := filepath.Rel(dst, name)
		got = append(got, filepath.ToSlash(rel))
	}
	slices.Sort(got)
	if want := []string{"a/b.go", "go.mod"}; !slices.Equal(got, want) {
		t.Errorf("copied %v, want %v", got, want)
	}
	t.Run("a destination inside the module is not copied into itself", func(t *testing.T) {
		inside := filepath.Join(root, "stage")
		if err := os.Mkdir(inside, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := copyModule(root, inside); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(inside, "stage")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stage/stage: %v", err)
		}
	})
}

func TestRunRefreshUsage(t *testing.T) {
	var stderr bytes.Buffer
	if code := run(t.Context(), []string{"refresh"}, &bytes.Buffer{}, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage:") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
}

func TestProposalCountsItsNotices(t *testing.T) {
	const share = "release-patterns: 1 of 1 shared"
	m := &manifest{Upstreams: map[string]upstreamDecl{"sonarr": {Repo: fixtureRepo, Branch: "develop"}}}
	from, to := map[string]string{"sonarr": fixtureRecorded}, map[string]string{"sonarr": fixtureHead}
	changed := []changedFile{{name: releaseDir + "/" + generated, data: []byte("x")}}
	for _, c := range []struct {
		name, body, log string
		notices         int
	}{
		{"one notice", "\n1 notice lists an upstream change outside the import, as a `community-data` issue. Merging records the commits above, which closes that issue, so review it first.\n", "\n1 notice\n", 1},
		{"two notices", "\n2 notices list upstream changes outside the import, one `community-data` issue each. Merging records the commits above, which closes those issues, so review them first.\n", "\n2 notices\n", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := propose(m, from, to, share, changed, make([]notice, c.notices))
			if !strings.HasSuffix(p.body, c.body) {
				t.Errorf("body:\n%s\nwant it to end with:\n%s", p.body, c.body)
			}
			if got := p.log(m, from, to, share); !strings.HasSuffix(got, c.log) {
				t.Errorf("log:\n%s\nwant it to end with %q", got, c.log)
			}
		})
	}
}

// TestGoldenDirectiveIsDocGos holds recordLabels' -run pattern to the one
// doc.go directive that re-records labels.json, since go generate runs
// nothing and exits 0 when no directive matches.
func TestGoldenDirectiveIsDocGos(t *testing.T) {
	dir := filepath.Join("..", "..", releaseDir)
	re := regexp.MustCompile(goldenDirective)
	var matched []string
	for line := range strings.SplitSeq(readText(t, filepath.Join(dir, "doc.go")), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "//go:generate ") && re.MatchString(line) {
			matched = append(matched, line)
		}
	}
	if len(matched) != 1 {
		t.Fatalf("%q selects %d directives: %q", goldenDirective, len(matched), matched)
	}
	t.Run("the directive re-records TestGoldenLabels", func(t *testing.T) {
		fields := strings.Fields(matched[0])
		i := slices.Index(fields, "-run")
		if !slices.Contains(fields, "UPDATE_GOLDEN=1") || !slices.Contains(fields, "test") || i < 0 || i+1 == len(fields) || fields[i+1] != "^TestGoldenLabels$" {
			t.Errorf("directive %q does not run go test -run ^TestGoldenLabels$ with UPDATE_GOLDEN=1", matched[0])
		}
	})
	t.Run("the release package declares TestGoldenLabels", func(t *testing.T) {
		names, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		found := slices.ContainsFunc(names, func(name string) bool {
			return strings.Contains(readText(t, name), "\nfunc TestGoldenLabels(t *testing.T) {\n")
		})
		if !found {
			t.Error("no func TestGoldenLabels in internal/release")
		}
	})
}
