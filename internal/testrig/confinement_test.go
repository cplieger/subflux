package testrig

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/cplieger/subflux"

// importRule confines a dependency to the packages allowed to import it
// directly or, when forbidden is set, keeps it out of those importers
// alone. imported and each allowed or forbidden entry match a path or,
// ending in "/...", a path and everything beneath it. everyPackage extends
// the check from this module's packages to every non-stdlib package in the
// build; production checks only non-test imports, so any _test.go file may
// import it.
type importRule struct {
	imported     string
	allowed      []string
	forbidden    []string
	everyPackage bool
	production   bool
}

// importRules is the package confinement table.
var importRules = []importRule{
	releaseRule(modulePath),
	dialhookRule(modulePath),
	providertestRule(modulePath),
	proxytestRule(modulePath),
	execRule(modulePath),
	sysRule(modulePath),
	{imported: "go.etcd.io/bbolt/...", allowed: []string{"go.etcd.io/bbolt/...", "github.com/cplieger/bolttable/..."}, everyPackage: true},
	{imported: "github.com/cplieger/bolttable/...", allowed: []string{modulePath + "/internal/statedb/..."}},
	plexapiRule(modulePath),
	jellyapiRule(modulePath),
	arrapiRule(modulePath),
	scheduleRule(modulePath),
	langtagRule(modulePath),
	xtextLanguageRule(),
}

// langtagRule keeps every langtag major behind internal/language, the one
// canonicalizer, so no other package grades or parses a tag its own way.
func langtagRule(module string) importRule {
	return importRule{imported: "github.com/cplieger/langtag/...", allowed: []string{module + "/internal/language"}}
}

// xtextLanguageRule keeps x/text's tags out of the module: they reach it
// only through langtag, whose tables are CLDR 48's and not x/text's.
func xtextLanguageRule() importRule {
	return importRule{imported: "golang.org/x/text/language/..."}
}

// arrapiRule keeps every arrapi major behind the Sonarr and Radarr adapters,
// so no other package depends on an arr's wire shapes.
func arrapiRule(module string) importRule {
	return importRule{
		imported: "github.com/cplieger/arrapi/...",
		allowed:  []string{module + "/internal/mediasource/arr/...", module + "/internal/mediasource/sonarr", module + "/internal/mediasource/radarr"},
	}
}

// plexapiRule keeps every plexapi major behind the Plex adapter, which
// turns its errors into the media server set's words, so no other package
// depends on Plex's wire shapes or reads its error text.
func plexapiRule(module string) importRule {
	return importRule{imported: "github.com/cplieger/plexapi/...", allowed: []string{module + "/internal/mediaserver/plex"}}
}

// jellyapiRule keeps jellyapi behind the Jellyfin adapter, as plexapiRule
// does for Plex.
func jellyapiRule(module string) importRule {
	return importRule{imported: "github.com/cplieger/jellyapi/...", allowed: []string{module + "/internal/mediaserver/jellyfin"}}
}

// scheduleRule keeps scan out of settings, which holds the scan section's
// Schedule from mediasource: scan imports status, so settings importing scan
// would make a cycle once status is built over settings.
func scheduleRule(module string) importRule {
	return importRule{imported: module + "/internal/scan", forbidden: []string{module + "/internal/settings/..."}}
}

// dialhookRule keeps the test dial seam inside the provider boundary and its
// test server: no adapter or other production code can carry a dial past
// the Client's host pin.
func dialhookRule(module string) importRule {
	return importRule{
		imported:   module + "/internal/provider/internal/dialhook",
		allowed:    []string{module + "/internal/provider", module + "/internal/provider/providertest"},
		production: true,
	}
}

// proxytestRule keeps the proxy test rig out of every production build.
func proxytestRule(module string) importRule {
	return importRule{imported: module + "/internal/proxytest", production: true}
}

// providertestRule keeps the in-memory provider server out of every
// production build.
func providertestRule(module string) importRule {
	return importRule{imported: module + "/internal/provider/providertest", production: true}
}

// execRule keeps the service's child processes behind the one ffmpeg
// runner, which owns their deadlines and output caps and discards their
// stderr.
// release-patterns, which the image never ships, runs the go toolchain to
// re-record labels.json against regenerated patterns. proxytest, kept out
// of every production build, restarts the test binary under a proxy
// environment.
func execRule(module string) importRule {
	return importRule{imported: "os/exec", allowed: []string{module + "/internal/subsync/ffmpeg", module + "/cmd/release-patterns", module + "/internal/proxytest"}, production: true}
}

// sysRule keeps raw system calls in the one writer of files beside videos,
// whose publish chain owns their errno fallbacks.
func sysRule(module string) importRule {
	return importRule{imported: "golang.org/x/sys/...", allowed: []string{module + "/internal/mediawrite"}, production: true}
}

// releaseRule keeps release.Parsed inside search's packages: rank, the
// provider adapters and the engine.
func releaseRule(module string) importRule {
	return importRule{
		imported: module + "/internal/release",
		allowed:  []string{module + "/internal/rank", module + "/internal/provider/...", module + "/internal/search"},
	}
}

// providerHTTPRoots are trees whose subpackages may not build a raw net/http
// client or transport; the provider boundary owns the one client.
var providerHTTPRoots = []string{"internal/provider"}

func TestImportConfinement(t *testing.T) {
	pkgs := goList(t, absDir(t, moduleRoot), "./...")
	inSource, err := sourceViolations(absDir(t, moduleRoot), modulePath, importRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range union(importViolations(pkgs, modulePath, importRules), inSource) {
		t.Error(v)
	}
}

// adapterHosts are the trees that may import a provider adapter: the provider
// boundary itself, the composition root and this rig.
var adapterHosts = []string{"internal/provider", "internal/app", "internal/testrig"}

// registryReaders are the only files outside adapterHosts that may read the
// provider table, both registry tests over every entry.
var registryReaders = []string{"internal/search/engine_test.go", "internal/settings/docs_test.go"}

// TestAdapterConfinement refuses an adapter import, tests included, outside
// adapterHosts, so adding or removing an adapter edits no test outside it.
func TestAdapterConfinement(t *testing.T) {
	vs, err := adapterViolations(moduleRoot, modulePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Error(v)
	}
}

func TestProviderHTTP(t *testing.T) {
	pkgs := goList(t, absDir(t, moduleRoot), "./...")
	vs, err := rawHTTPViolations(pkgs, modulePath, providerHTTPRoots)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Error(v)
	}
}

// TestConfinementRulesSetOneList: violation reads forbidden alone when it is
// set, so a rule setting both lists would check only half of what it says.
func TestConfinementRulesSetOneList(t *testing.T) {
	for _, r := range importRules {
		if len(r.allowed) > 0 && len(r.forbidden) > 0 {
			t.Errorf("rule for %s sets both allowed and forbidden", r.imported)
		}
	}
}

func TestConfinementChecker(t *testing.T) {
	const fixture = "example.com/confinement"
	pkgs := goList(t, absDir(t, "testdata/confinement"), "./...")

	t.Run("planted import", func(t *testing.T) {
		rules := []importRule{{imported: fixture + "/b", allowed: []string{fixture + "/c"}}}
		got := importViolations(pkgs, fixture, rules)
		want := []string{fixture + "/a imports " + fixture + "/b, allowed only in [" + fixture + "/c]"}
		if !slices.Equal(got, want) {
			t.Errorf("violations = %q, want %q", got, want)
		}
	})
	t.Run("allowed importer", func(t *testing.T) {
		rules := []importRule{{imported: fixture + "/b", allowed: []string{fixture + "/..."}}}
		if got := importViolations(pkgs, fixture, rules); len(got) != 0 {
			t.Errorf("violations = %q, want none", got)
		}
	})
	t.Run("forbidden importer", func(t *testing.T) {
		rules := []importRule{{imported: fixture + "/b", forbidden: []string{fixture + "/a"}}}
		want := []string{fixture + "/a imports " + fixture + "/b, forbidden in [" + fixture + "/a]"}
		if got := importViolations(pkgs, fixture, rules); !slices.Equal(got, want) {
			t.Errorf("violations = %q, want %q", got, want)
		}
		rules[0].forbidden = []string{fixture + "/c/..."}
		if got := importViolations(pkgs, fixture, rules); len(got) != 0 {
			t.Errorf("another importer forbidden: violations = %q, want none", got)
		}
	})
	t.Run("every package", func(t *testing.T) {
		rule := importRule{imported: fixture + "/b"}
		if got := importViolations(pkgs, "example.com/other", []importRule{rule}); len(got) != 0 {
			t.Errorf("module-only rule outside its module: violations = %q, want none", got)
		}
		rule.everyPackage = true
		if got := importViolations(pkgs, "example.com/other", []importRule{rule}); len(got) != 1 {
			t.Errorf("every-package rule: violations = %q, want the one planted import", got)
		}
	})
	t.Run("a sibling _test directory and a tagged file", func(t *testing.T) {
		rules := []importRule{{imported: fixture + "/h"}}
		sibling := fixture + "/h_test imports " + fixture + "/h, allowed only in []"
		if got := importViolations(pkgs, fixture, rules); !slices.Equal(got, []string{sibling}) {
			t.Errorf("go list violations = %q, want %q", got, []string{sibling})
		}
		got, err := sourceViolations(absDir(t, "testdata/confinement"), fixture, rules)
		slices.Sort(got)
		if want := []string{fixture + "/f imports " + fixture + "/h, allowed only in []", sibling}; err != nil || !slices.Equal(got, want) {
			t.Errorf("source violations = %q, %v; want %q", got, err, want)
		}
	})
	t.Run("release row", func(t *testing.T) {
		rule := releaseRule(fixture)
		got := importViolations(pkgs, fixture, []importRule{rule})
		want := []string{fmt.Sprintf("%s/internal/other imports %s/internal/release, allowed only in %v", fixture, fixture, rule.allowed)}
		if !slices.Equal(got, want) {
			t.Errorf("violations = %q, want %q", got, want)
		}
	})
	t.Run("production row", func(t *testing.T) {
		rule := importRule{imported: fixture + "/d", production: true}
		want := []string{fmt.Sprintf("%s/f imports %s/d, allowed only in []", fixture, fixture)}
		if got := importViolations(pkgs, fixture, []importRule{rule}); !slices.Equal(got, want) {
			t.Errorf("production: violations = %q, want %q", got, want)
		}
		rule.production = false
		if got := importViolations(pkgs, fixture, []importRule{rule}); len(got) != 2 {
			t.Errorf("every import: violations = %q, want f's and e's test import", got)
		}
	})
	t.Run("dialhook, providertest, exec and x/sys rows", func(t *testing.T) {
		for _, rule := range []importRule{dialhookRule(fixture), providertestRule(fixture), execRule(fixture), sysRule(fixture)} {
			if !rule.production || rule.imported == "" {
				t.Errorf("row %+v checks test imports or nothing", rule)
			}
		}
		if dialhookRule(fixture).violation(fixture+"/internal/provider/gestdown", fixture+"/internal/provider/internal/dialhook") == "" {
			t.Error("an adapter may import dialhook")
		}
		if providertestRule(fixture).violation(fixture+"/internal/provider", fixture+"/internal/provider/providertest") == "" {
			t.Error("the boundary may import providertest")
		}
		if execRule(fixture).violation(fixture+"/internal/subsync", "os/exec") == "" {
			t.Error("subsync may run a child process")
		}
		if got := execRule(fixture).violation(fixture+"/internal/subsync/ffmpeg", "os/exec"); got != "" {
			t.Errorf("the runner may not run a child process: %s", got)
		}
		if got := execRule(fixture).violation(fixture+"/cmd/release-patterns", "os/exec"); got != "" {
			t.Errorf("release-patterns may not run the go toolchain: %s", got)
		}
		if execRule(fixture).violation(fixture+"/cmd/subflux", "os/exec") == "" {
			t.Error("the service binary may run a child process")
		}
		if sysRule(fixture).violation(fixture+"/internal/statedb", "golang.org/x/sys/unix") == "" {
			t.Error("statedb may make a raw system call")
		}
		if got := sysRule(fixture).violation(fixture+"/internal/mediawrite", "golang.org/x/sys/unix"); got != "" {
			t.Errorf("the writer may not make a raw system call: %s", got)
		}
	})
	t.Run("arrapi and schedule rows", func(t *testing.T) {
		arr := arrapiRule(fixture)
		for _, importer := range []string{fixture + "/internal/mediasource/arr", fixture + "/internal/mediasource/arr/arrtest", fixture + "/internal/mediasource/sonarr", fixture + "/internal/mediasource/radarr"} {
			if got := arr.violation(importer, "github.com/cplieger/arrapi/v4"); got != "" {
				t.Errorf("an adapter may not import arrapi: %s", got)
			}
		}
		for _, importer := range []string{fixture + "/internal/scan", fixture + "/internal/mediasource", fixture + "/internal/app"} {
			if !matchPath(arr.imported, "github.com/cplieger/arrapi/v4") || arr.violation(importer, "github.com/cplieger/arrapi/v4") == "" {
				t.Errorf("%s may import arrapi", importer)
			}
		}
		if scheduleRule(fixture).violation(fixture+"/internal/settings", fixture+"/internal/scan") == "" {
			t.Error("settings may import scan")
		}
		if got := scheduleRule(fixture).violation(fixture+"/internal/app", fixture+"/internal/scan"); got != "" {
			t.Errorf("app may not import scan: %s", got)
		}
	})
	t.Run("plexapi and jellyapi rows", func(t *testing.T) {
		rows := []struct {
			rule    importRule
			adapter string
			imports []string
		}{
			{plexapiRule(fixture), fixture + "/internal/mediaserver/plex", []string{"github.com/cplieger/plexapi/v4", "github.com/cplieger/plexapi/v5"}},
			{jellyapiRule(fixture), fixture + "/internal/mediaserver/jellyfin", []string{"github.com/cplieger/jellyapi", "github.com/cplieger/jellyapi/v2"}},
		}
		for _, row := range rows {
			for _, imp := range row.imports {
				if !matchPath(row.rule.imported, imp) {
					t.Errorf("the row for %s does not match %s", row.rule.imported, imp)
				}
				if got := row.rule.violation(row.adapter, imp); got != "" {
					t.Errorf("the adapter may not import its library: %s", got)
				}
				for _, importer := range []string{fixture + "/internal/mediaserver", fixture + "/internal/mediaserver/servertest", fixture + "/internal/app", row.adapter + "/wire"} {
					if row.rule.violation(importer, imp) == "" {
						t.Errorf("%s may import %s", importer, imp)
					}
				}
			}
			if row.rule.production {
				t.Errorf("the row for %s skips test imports", row.rule.imported)
			}
		}
		if plexapiRule(fixture).violation(fixture+"/internal/mediaserver/plex", "github.com/cplieger/jellyapi") != "" || jellyapiRule(fixture).violation(fixture+"/internal/mediaserver/jellyfin", "github.com/cplieger/plexapi/v4") != "" {
			t.Error("a row refuses an import it does not name")
		}
	})
	t.Run("langtag and x/text rows", func(t *testing.T) {
		lt := langtagRule(fixture)
		if got := lt.violation(fixture+"/internal/language", "github.com/cplieger/langtag/v3/names"); got != "" {
			t.Errorf("language may not import langtag: %s", got)
		}
		for _, imp := range []string{"github.com/cplieger/langtag/v3", "github.com/cplieger/langtag/v4", "github.com/cplieger/langtag"} {
			if !matchPath(lt.imported, imp) || lt.violation(fixture+"/internal/search", imp) == "" {
				t.Errorf("search may import %s", imp)
			}
		}
		xt := xtextLanguageRule()
		for _, importer := range []string{fixture + "/internal/language", fixture + "/internal/subtitleenc"} {
			if !matchPath(xt.imported, "golang.org/x/text/language") || xt.violation(importer, "golang.org/x/text/language") == "" {
				t.Errorf("%s may import x/text/language", importer)
			}
		}
		if matchPath(xt.imported, "golang.org/x/text/unicode/norm") || matchPath(xt.imported, "golang.org/x/text/encoding") {
			t.Error("the x/text row refuses packages other than x/text/language")
		}
		if lt.production || xt.production {
			t.Error("a language row skips test imports")
		}
	})
	t.Run("adapter rows", func(t *testing.T) {
		const p = fixture + "/internal/provider/"
		for _, imp := range []string{p + "archive", p + "providertest", fixture + "/internal/provider", fixture + "/internal/providercalls"} {
			if got := adapterImport(fixture, "internal/search/a_test.go", imp); got != "" {
				t.Errorf("a shared package names an adapter: %s", got)
			}
		}
		for _, imp := range []string{p + "gestdown", p + "animemap", p + "opensubtitles/wire"} {
			if adapterImport(fixture, "internal/search/a_test.go", imp) == "" {
				t.Errorf("a generic suite may import %s", imp)
			}
		}
		for _, file := range registryReaders {
			if got := adapterImport(fixture, file, p+"providers"); got != "" {
				t.Errorf("a registry test may not read the table: %s", got)
			}
		}
		if adapterImport(fixture, "internal/settings/document_test.go", p+"providers") == "" {
			t.Error("a generic suite may read the provider table")
		}
	})
	t.Run("adapter walk", func(t *testing.T) {
		const m = "example.com/adapters"
		got, err := adapterViolations("testdata/adapters", m)
		if err != nil {
			t.Fatal(err)
		}
		at := func(file string) string {
			return fmt.Sprintf("%s imports adapter %s/internal/provider/gestdown, allowed only under %v", file, m, adapterHosts)
		}
		want := []string{
			at("internal/cgo/cgo.go"),
			at("internal/search/search.go"),
			at("internal/search/search_test.go"),
			at("internal/search/tagged_test.go"),
			at("internal/search/x_test.go"),
			at("internal/tagged/tagged.go"),
			at("internal/x_test/x.go"),
		}
		if !slices.Equal(got, want) {
			t.Errorf("violations = %q, want %q", got, want)
		}
	})
	t.Run("raw client", func(t *testing.T) {
		got, err := rawHTTPViolations(pkgs, fixture, []string{""})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			"a/a.go:10: raw http.Client",
			"a/a.go:11: raw http.DefaultTransport",
			"a/a.go:15: raw http.Get",
		}
		if !slices.Equal(got, want) {
			t.Errorf("violations = %q, want %q", got, want)
		}
	})
}

// importViolations reports each direct import a rule forbids, once per
// importer and imported path, test variants folded into their package, so a
// package's own tests may import it.
func importViolations(pkgs []listedPackage, module string, rules []importRule) []string {
	var out []string
	for _, p := range pkgs {
		if p.Standard || p.Module == nil {
			continue
		}
		importer := basePackage(p.ImportPath)
		for _, r := range rules {
			if !r.everyPackage && p.Module.Path != module || r.production && importer != p.ImportPath {
				continue
			}
			for _, imp := range p.Imports {
				imp = basePackage(imp)
				if imp == importer || !matchPath(r.imported, imp) {
					continue
				}
				v := r.violation(importer, imp)
				if v != "" && !slices.Contains(out, v) {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

// violation describes importer's import of imp if r refuses it, else "".
func (r importRule) violation(importer, imp string) string {
	matches := func(p string) bool { return matchPath(p, importer) }
	if len(r.forbidden) > 0 {
		if slices.ContainsFunc(r.forbidden, matches) {
			return fmt.Sprintf("%s imports %s, forbidden in %v", importer, imp, r.forbidden)
		}
		return ""
	}
	if slices.ContainsFunc(r.allowed, matches) {
		return ""
	}
	return fmt.Sprintf("%s imports %s, allowed only in %v", importer, imp, r.allowed)
}

// adapterViolations reports each adapterImport refusal outside adapterHosts
// in every file walkImports reads.
func adapterViolations(root, module string) ([]string, error) {
	var out []string
	err := walkImports(root, func(rel string, imports []string) {
		dir := filepath.ToSlash(filepath.Dir(rel))
		if slices.ContainsFunc(adapterHosts, func(h string) bool { return dir == h || under(h, dir) }) {
			return
		}
		for _, ip := range imports {
			if v := adapterImport(module, rel, ip); v != "" {
				out = append(out, v)
			}
		}
	})
	return out, err
}

// sourceViolations reports each import rules refuse in every file
// walkImports reads, a production rule skipping _test.go files, so a file
// go list leaves out, behind a build tag or for another platform, is checked.
func sourceViolations(root, module string, rules []importRule) ([]string, error) {
	var out []string
	err := walkImports(root, func(rel string, imports []string) {
		importer := module
		if dir := filepath.ToSlash(filepath.Dir(rel)); dir != "." {
			importer += "/" + dir
		}
		for _, r := range rules {
			if r.production && strings.HasSuffix(rel, "_test.go") {
				continue
			}
			for _, imp := range imports {
				if imp == importer || !matchPath(r.imported, imp) {
					continue
				}
				if v := r.violation(importer, imp); v != "" && !slices.Contains(out, v) {
					out = append(out, v)
				}
			}
		}
	})
	return out, err
}

// walkImports calls visit with the slash-separated path below root and the
// imports of every .go file beneath root, the module's directory, in the
// directories `./...` covers, whatever its build tags. It walks the tree
// itself rather than read `go list`: go test caches a result on the
// directories and files the test opens, so a new file reruns it, and go list
// leaves out tagged files and a directory holding only those.
func walkImports(root string, visit func(rel string, imports []string)) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			return skipDir(path, rel, d.Name())
		}
		if !strings.HasSuffix(d.Name(), ".go") || ignoredName(d.Name()) {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		imports := make([]string, 0, len(f.Imports))
		for _, imp := range f.Imports {
			ip, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, ip)
		}
		visit(rel, imports)
		return nil
	})
}

// union is a with each entry of b it lacks.
func union(a, b []string) []string {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}
	return a
}

// skipDir returns fs.SkipDir for a directory `./...` leaves out: testdata,
// one named with a leading "." or "_", and another module's root.
func skipDir(path, rel, name string) error {
	if rel == "." {
		return nil
	}
	if name == "testdata" || ignoredName(name) {
		return fs.SkipDir
	}
	if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
		return fs.SkipDir
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ignoredName reports a name the go command ignores (`go help packages`).
func ignoredName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// adapterImport describes file's import of imp if it reaches a provider
// adapter, or the provider table from a file other than a registry reader,
// else "". archive and providertest are shared by every adapter and name
// none; animemap names the anime adapters.
func adapterImport(module, file, imp string) string {
	rest, ok := strings.CutPrefix(imp, module+"/internal/provider/")
	if !ok {
		return ""
	}
	switch name, _, _ := strings.Cut(rest, "/"); name {
	case "archive", "providertest":
		return ""
	case "providers":
		if slices.Contains(registryReaders, file) {
			return ""
		}
		return fmt.Sprintf("%s imports %s, read only by %v", file, imp, registryReaders)
	}
	return fmt.Sprintf("%s imports adapter %s, allowed only under %v", file, imp, adapterHosts)
}

// rawHTTPViolations parses the non-test files of every module package beneath
// a root (relative to module; "" is the module root) and reports each raw
// net/http client, transport or default-client call, as dir/file:line.
func rawHTTPViolations(pkgs []listedPackage, module string, roots []string) ([]string, error) {
	var out []string
	for _, p := range pkgs {
		if p.Module == nil || p.Module.Path != module || p.ImportPath != basePackage(p.ImportPath) {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, module), "/")
		if !slices.ContainsFunc(roots, func(root string) bool { return under(root, rel) }) {
			continue
		}
		for _, name := range p.GoFiles {
			vs, err := rawHTTPInFile(filepath.Join(p.Dir, name), filepath.ToSlash(filepath.Join(rel, name)))
			if err != nil {
				return nil, err
			}
			out = append(out, vs...)
		}
	}
	return out, nil
}

// rawHTTPSelectors are the net/http names that build or use a client outside
// the provider boundary's.
var rawHTTPSelectors = []string{"Client", "Transport", "DefaultClient", "DefaultTransport", "Get", "Head", "Post", "PostForm"}

func rawHTTPInFile(path, shown string) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	local := ""
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == "net/http" {
			local = "http"
			if imp.Name != nil {
				local = imp.Name.Name
			}
		}
	}
	if local == "" || local == "_" {
		return nil, nil
	}
	if local == "." {
		return []string{fmt.Sprintf("%s: net/http dot import", shown)}, nil
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == local && slices.Contains(rawHTTPSelectors, sel.Sel.Name) {
			out = append(out, fmt.Sprintf("%s:%d: raw http.%s", shown, fset.Position(sel.Pos()).Line, sel.Sel.Name))
		}
		return true
	})
	return out, nil
}

// basePackage folds a test variant ("p [p.test]", "p_test [p.test]") and
// the generated test main ("p.test") into p. Only the variant suffix names a
// test: a directory named p_test is a package of its own.
func basePackage(importPath string) string {
	path, variant, ok := strings.Cut(importPath, " ")
	if !ok {
		return strings.TrimSuffix(path, ".test")
	}
	if tested := strings.TrimSuffix(strings.Trim(variant, "[]"), ".test"); path == tested+"_test" {
		return tested
	}
	return path
}

func matchPath(pattern, path string) bool {
	if tree, ok := strings.CutSuffix(pattern, "/..."); ok {
		return path == tree || strings.HasPrefix(path, tree+"/")
	}
	return path == pattern
}

// under reports whether rel is a package strictly beneath root.
func under(root, rel string) bool {
	if root == "" {
		return rel != ""
	}
	return strings.HasPrefix(rel, root+"/")
}
