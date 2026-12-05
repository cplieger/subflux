package accounts

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

func originsConfig(t *testing.T, origins ...string) Config {
	t.Helper()
	c, errs := ParseConfig(section(map[string]any{keyPasskeyOrigins: origins}))
	if errs != nil {
		t.Fatalf("origins %v: %v", origins, errs)
	}
	return c
}

func TestCheckOrigins(t *testing.T) {
	refused := []struct {
		name    string
		origins []string
		path    string
	}{
		{"no common host", []string{"https://a.example", "https://b.example"}, "auth.passkey_origins"},
		{"siblings under an unlisted parent", []string{"https://app.nas.example", "https://tv.nas.example"}, "auth.passkey_origins"},
		{"an IPv4 host", []string{"https://192.168.1.5"}, "auth.passkey_origins[0]"},
		{"an IPv6 host", []string{"https://nas.example", "https://[fd00::5]:8443"}, "auth.passkey_origins[1]"},
		{"a path", []string{"https://nas.example/subflux"}, "auth.passkey_origins[0]"},
		{"a query", []string{"https://nas.example?x=1"}, "auth.passkey_origins[0]"},
		{"plain http off localhost", []string{"http://nas.example"}, "auth.passkey_origins[0]"},
		{"plain http in capitals off localhost", []string{"HTTP://nas.example"}, "auth.passkey_origins[0]"},
		{"plain http at localhost", []string{"http://localhost:8374"}, "auth.passkey_origins[0]"},
		{"https at localhost replaced by plain http", []string{"https://localhost", "http://localhost:8374"}, "auth.passkey_origins[1]"},
		{"no scheme", []string{"nas.example"}, "auth.passkey_origins[0]"},
		{"a single-label host", []string{"https://nas"}, "auth.passkey_origins"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			_, errs := ParseConfig(section(map[string]any{keyPasskeyOrigins: c.origins}))
			only(t, errs, c.path, "")
		})
	}

	t.Run("one list in two orders gives one RP ID", func(t *testing.T) {
		a := originsConfig(t, "https://app.nas.example", "https://nas.example:8443", "https://NAS.example")
		b := originsConfig(t, "https://NAS.example", "https://nas.example:8443", "https://app.nas.example")
		if a.get().rpID != "nas.example" || b.get().rpID != "nas.example" {
			t.Errorf("RP IDs %q and %q, want nas.example for both", a.get().rpID, b.get().rpID)
		}
	})
	t.Run("localhost over https", func(t *testing.T) {
		if c := originsConfig(t, "https://localhost:8374").get(); c.rpID != "localhost" {
			t.Errorf("RP ID %q, want localhost", c.rpID)
		}
	})
	t.Run("an empty list turns passkeys off", func(t *testing.T) {
		if c := originsConfig(t).get(); c.rpID != "" || c.origins != nil {
			t.Errorf("empty list: RP ID %q, origins %v; want none", c.rpID, c.origins)
		}
	})

	c := originsConfig(t, "https://nas.example", "https://app.nas.example:8443")
	t.Run("an origin outside allowed_hosts", func(t *testing.T) {
		only(t, CheckHosts(c, []string{"nas.example"}), "auth.passkey_origins[1]", "")
	})
	t.Run("every origin listed", func(t *testing.T) {
		if errs := CheckHosts(c, []string{"app.nas.example", "nas.example"}); errs != nil {
			t.Errorf("errors %v, want none", errs)
		}
	})
	t.Run("an empty allowed_hosts lists every host", func(t *testing.T) {
		if errs := CheckHosts(c, nil); errs != nil {
			t.Errorf("errors %v, want none", errs)
		}
	})
	t.Run("the OIDC callback's host outside allowed_hosts", func(t *testing.T) {
		on := parsed(t, map[string]any{
			keyOIDCEnabled: yes, keyOIDCIssuer: "https://idp.example", keyOIDCClientID: "subflux", keyOIDCSecret: "s3cret",
			keyOIDCRedirect: "https://Login.Example." + callbackPath, keyOIDCName: testProviderName,
		})
		only(t, CheckHosts(on, []string{"nas.example"}), "auth.oidc_redirect_url", "its host login.example must be listed in server.allowed_hosts")
		if errs := CheckHosts(on, []string{"nas.example", "login.example"}); errs != nil {
			t.Errorf("errors %v with the callback's host listed, want none", errs)
		}
		off := parsed(t, map[string]any{keyOIDCRedirect: "https://login.example" + callbackPath})
		if errs := CheckHosts(off, []string{"nas.example"}); errs != nil {
			t.Errorf("errors %v with OIDC off, want none", errs)
		}
	})
	t.Run("each origin's host is compared in canonical form", func(t *testing.T) {
		upper := originsConfig(t, "https://NAS.Example")
		if errs := CheckHosts(upper, []string{"nas.example"}); errs != nil {
			t.Errorf("errors %v, want none", errs)
		}
		if got := upper.get().origins; !slices.Equal(got, []string{"https://nas.example"}) {
			t.Errorf("origins %v, want the lowercase origin", got)
		}
	})
}

// TestPlainHTTPRuleReadsTheParsedScheme pins the access owner's rule for
// parseOrigin: plain http is decided by o.Scheme() == "http", never by the
// origin's display text. Origin.String emits the scheme in lowercase, so
// the behavioural rows cannot tell the two apart; this reads the source.
func TestPlainHTTPRuleReadsTheParsedScheme(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "origins.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fn *ast.FuncDecl
	for _, d := range f.Decls {
		if d, ok := d.(*ast.FuncDecl); ok && d.Name.Name == "parseOrigin" {
			fn = d
		}
	}
	if fn == nil {
		t.Fatal("origins.go has no parseOrigin")
	}
	var scheme bool
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			call, ok := n.X.(*ast.CallExpr)
			lit, isLit := n.Y.(*ast.BasicLit)
			if sel, isSel := callSelector(call, ok); isSel && sel == "Scheme" && n.Op == token.EQL && isLit && lit.Value == `"http"` {
				scheme = true
			}
		case *ast.CallExpr:
			if sel, ok := callSelector(n, true); ok && (sel == "String" || sel == "HasPrefix") {
				t.Errorf("parseOrigin calls %s: the plain-http rule reads the parsed scheme, never the display text", sel)
			}
		}
		return true
	})
	if !scheme {
		t.Error(`parseOrigin has no o.Scheme() == "http": the plain-http rule reads the parsed scheme`)
	}
}

// callSelector is the method or function name call selects, when ok.
func callSelector(call *ast.CallExpr, ok bool) (string, bool) {
	if !ok {
		return "", false
	}
	sel, isSel := call.Fun.(*ast.SelectorExpr)
	if !isSel {
		return "", false
	}
	return sel.Sel.Name, true
}
