package testrig

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/cplieger/go/apptest/importrules"
)

const modulePath = "github.com/cplieger/subflux"

// importRules is the package confinement table.
var importRules = []importrules.Rule{
	importrules.OnlyFrom("github.com/cplieger/releasename/...", "./internal/rank").
		Because("only rank may directly import the release-name reader, and it owns the comparison policy over its facts"),
	importrules.OnlyImports("./internal/rank", "./internal/enumtext", "./internal/epmarker", "./internal/errtext", "./internal/media",
		"github.com/cplieger/releasename", "github.com/cplieger/releasename/upstream").
		Because("rank may directly import only the release-name reader, enumtext, epmarker, errtext and media"),
	importrules.OnlyFrom("./internal/provider/internal/dialhook", "./internal/provider", "./internal/provider/providertest").Production().
		Because("no adapter or other production code can carry a test dial past the Client's host pin"),
	importrules.OnlyFrom("./internal/provider/providertest").Production().
		Because("the in-memory provider server stays out of every production build"),
	importrules.OnlyFrom("./internal/proxytest").Production().
		Because("the proxy test rig stays out of every production build"),
	importrules.OnlyFrom("os/exec", "./internal/subsync/ffmpeg", "./internal/provider/archive", "./internal/proxytest").Production().
		Because("the ffmpeg runner and the reader of rar files own their children's deadlines and output caps; proxytest restarts the test binary"),
	importrules.OnlyFrom("golang.org/x/sys/...", "./internal/mediawrite").Production().
		Because("raw system calls stay in the one writer of files beside videos, whose publish chain owns their errno fallbacks"),
	importrules.OnlyFrom("modernc.org/sqlite/...", "github.com/cplieger/go/sqlitestore/...").InDependencies(),
	importrules.OnlyFrom("github.com/cplieger/go/sqlitestore", "./internal/statedb/...", "./internal/accounts", "./internal/settings", "./internal/provider", "./internal/settingscalls",
		"./internal/server", "./internal/wirespec/accountcalls", "./internal/app", "./internal/status").Production().
		Because("the statements stand in statedb and in access's own part; the others open a save around them, and status lists the codes"),
	importrules.OnlyFrom("github.com/cplieger/plexapi/...", "./internal/mediaserver/plex").
		Because("the Plex adapter turns plexapi's errors into the media server set's words"),
	importrules.OnlyFrom("github.com/cplieger/jellyapi/...", "./internal/mediaserver/jellyfin").
		Because("the Jellyfin adapter turns jellyapi's errors into the media server set's words"),
	importrules.OnlyFrom("github.com/cplieger/arrapi/...", "./internal/mediasource/arr/...", "./internal/mediasource/sonarr", "./internal/mediasource/radarr", "./internal/rank").
		Because("only the arr adapters may directly import an arr's wire shapes, and rank arrapi's release-name packages"),
	importrules.NotFrom("./internal/scan", "./internal/settings/...").
		Because("scan imports status, so settings importing scan would make a cycle once status is built over settings"),
	importrules.OnlyFrom("github.com/cplieger/langtag/...", "./internal/language").
		Because("internal/language is the one canonicalizer"),
	importrules.OnlyFrom("golang.org/x/text/language/...").
		Because("tags reach the module only through langtag, whose tables are CLDR 48's and not x/text's"),
}

// adapterHosts are the trees that may import a provider adapter: the provider
// boundary itself, the composition root and this rig.
var adapterHosts = []string{"./internal/provider/...", "./internal/app/...", "./internal/testrig/..."}

// adapterRules confine each directory under internal/provider but the shared
// ones to adapterHosts, so adding or removing an adapter edits no test
// outside them, and the provider table to them and the two registry tests.
func adapterRules(t *testing.T) []importrules.Rule {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(moduleRoot, "internal", "provider"))
	if err != nil {
		t.Fatal(err)
	}
	var rules []importrules.Rule
	for _, e := range entries {
		switch e.Name() {
		case "archive", "providertest", "providers", "testdata":
		default:
			if e.IsDir() {
				rules = append(rules, importrules.OnlyFrom("./internal/provider/"+e.Name()+"/...", adapterHosts...))
			}
		}
	}
	registryTests := []string{"./internal/search", "./internal/settings"}
	return append(rules,
		importrules.OnlyFrom("./internal/provider/providers", slices.Concat(adapterHosts, registryTests, []string{"./internal/wirespec/accountcalls"})...),
		importrules.NotFrom("./internal/provider/providers", registryTests...).Production().
			Because("only the registry tests over every entry read the table"),
	)
}

// providerHTTPRoots are trees whose subpackages may not build a raw net/http
// client or transport; the provider boundary owns the one client.
var providerHTTPRoots = []string{"internal/provider"}

func TestImportConfinement(t *testing.T) {
	importrules.Check(t, append(slices.Clone(importRules), adapterRules(t)...))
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

func TestRawHTTPChecker(t *testing.T) {
	const fixture = "example.com/rawhttp"
	got, err := rawHTTPViolations(goList(t, absDir(t, "testdata/rawhttp"), "./..."), fixture, []string{""})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a/a.go:6: raw http.Client",
		"a/a.go:7: raw http.DefaultTransport",
		"a/a.go:11: raw http.Get",
	}
	if !slices.Equal(got, want) {
		t.Errorf("violations = %q, want %q", got, want)
	}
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

// under reports whether rel is a package strictly beneath root.
func under(root, rel string) bool {
	if root == "" {
		return rel != ""
	}
	return strings.HasPrefix(rel, root+"/")
}
