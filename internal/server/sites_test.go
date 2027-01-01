package server_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestSites(t *testing.T) {
	r := newRig(t)
	all := get[httpwire.List[wirespec.SiteDoc]](r, "sites.list", "/api/sites").Items
	if len(all) != 1 || all[0].ID != "asite" || all[0].Login != wirespec.SitePassword || all[0].Enabled {
		t.Fatalf("the sites = %+v, want the one, off", all)
	}
	if want := (wirespec.SiteDownloadsDoc{Left: 3, Of: 20, Until: nextDay}); all[0].Downloads == nil || *all[0].Downloads != want {
		t.Errorf("its downloads = %+v, want %+v", all[0].Downloads, want)
	}
	got := get[wirespec.SiteSettingsDoc](r, "sites.get", "/api/sites/asite")
	if got.Value.Enabled || got.Secrets["password"] != "not_set" || got.Tag == "" {
		t.Errorf("one nobody has set up = %+v", got)
	}
	body := `{"value":{"options":{"use_hash":false,"include_ai_translated":false,"include_machine_translated":false},"username":"me","languages":[],"priority":3,"enabled":true},"secrets":{"password":"pw","api_key":"k"}}`
	status, e := r.call("sites.save", http.MethodPut, "/api/sites/asite", body, &got, "If-Match", `"`+got.Tag+`"`)
	if status != http.StatusOK || !got.Value.Enabled || got.Secrets["password"] != "usable" || got.Saved == nil || got.Saved.By != "somebody" {
		t.Fatalf("save = %d %s %+v", status, e.Code, got)
	}
	at, fields := r.refusedAt("sites.save", http.MethodPut, "/api/sites/asite", strings.Replace(body, `"priority":3`, `"priority":101`, 1), "If-Match", `"`+got.Tag+`"`)
	wantField(t, "a priority too high", at, fields, "value.priority range")
	at, fields = r.refusedAt("sites.save", http.MethodPut, "/api/sites/asite", strings.Replace(body, `"languages":[]`, `"languages":["fr","fr"]`, 1), "If-Match", `"`+got.Tag+`"`)
	wantField(t, "a language twice", at, fields, "value.languages[1] duplicate")
	if status, e := r.call("sites.get", http.MethodGet, "/api/sites/other", "", nil); status != http.StatusNotFound || e.Code != "site_unknown" {
		t.Errorf("one there is not = %d %s", status, e.Code)
	}
}

// TestResumeSite: what it does to the site's waits is providercalls' TestResume.
func TestResumeSite(t *testing.T) {
	r := newRig(t)
	if status, e := r.call("sites.resume", http.MethodPost, "/api/sites/other/resume", "", nil); status != http.StatusNotFound || e.Code != "site_unknown" {
		t.Errorf("one there is not = %d %s, want 404 site_unknown", status, e.Code)
	}
	if site, said := r.logs.AttrValue("provider.rest.ended", "provider"); said {
		t.Errorf("the log says that %q is asked again", site)
	}
	if status, e := r.call("sites.resume", http.MethodPost, "/api/sites/asite/resume", "", nil); status != http.StatusNoContent {
		t.Errorf("resume = %d %s, want 204", status, e.Code)
	}
	if site, _ := r.logs.AttrValue("provider.rest.ended", "provider"); site != "asite" {
		t.Errorf("the log says that %q is asked again, want asite", site)
	}
}

func TestSiteTest(t *testing.T) {
	r := newRig(t)
	try := func(secrets string) (doc wirespec.TestDoc) {
		t.Helper()
		body := `{"value":{"options":{"use_hash":false,"include_ai_translated":false,"include_machine_translated":false},"username":"me","languages":[],"priority":0,"enabled":false},"secrets":{` + secrets + `}}`
		if status, e := r.call("sites.test", http.MethodPost, "/api/sites/asite/test", body, &doc); status != http.StatusOK {
			t.Fatalf("test = %d %s %+v", status, e.Code, e.Fields)
		}
		return doc
	}
	if got := try(`"api_key":"k"`); got.OK || got.Reason != wirespec.TestLogin {
		t.Errorf("without its password: %+v", got)
	}
	if got := try(`"api_key":"k","password":"pw"`); !got.OK || r.signedIn.Load().Password.Reveal() != "pw" || r.signedIn.Load().Username != "me" {
		t.Errorf("a whole login: %+v", got)
	}
	r.siteRefuses = provider.Fail(provider.Auth, errtext.Say("the login was refused"))
	if got := try(`"api_key":"k","password":"wrong"`); got.OK || got.Reason != wirespec.TestUnauthorized || strings.Contains(got.Message, "wrong") {
		t.Errorf("a refused login: %+v", got)
	}
	if st := get[wirespec.SiteSettingsDoc](r, "sites.get", "/api/sites/asite"); st.Saved != nil {
		t.Errorf("a test saved something: %+v", st)
	}
}

// Test makes the site a provider.Tester.
func (s site) Test(context.Context) error {
	return *s.refuses
}

// TestTokenTest: a person learns whether TMDB takes a token before they save it.
func TestTokenTest(t *testing.T) {
	r := newRig(t)
	try := func(secrets string) (doc wirespec.TestDoc) {
		t.Helper()
		if status, e := r.call("settings.metadata.test", http.MethodPost, "/api/settings/metadata/test", `{"value":{},"secrets":{`+secrets+`}}`, &doc); status != http.StatusOK {
			t.Fatalf("test = %d %s %+v", status, e.Code, e.Fields)
		}
		return doc
	}
	if got := try(""); got.OK || got.Reason != wirespec.TestLogin || r.tried != "" {
		t.Errorf("with no token at all: %+v, asked with %q", got, r.tried)
	}
	if got := try(`"tmdb_token":"typed"`); !got.OK || r.tried != "typed" {
		t.Errorf("one TMDB takes: %+v, asked with %q", got, r.tried)
	}
	r.tokenRefused = fmt.Errorf("reading it: %w", mediasource.ErrCatalogueRefused)
	if got := try(`"tmdb_token":"typed"`); got.OK || got.Reason != wirespec.TestUnauthorized {
		t.Errorf("one TMDB refuses: %+v", got)
	}
	r.tokenRefused = errStranger{}
	if got := try(`"tmdb_token":"typed"`); got.OK || got.Reason != wirespec.TestUnreachable || strings.Contains(got.Message, errStranger{}.Error()) {
		t.Errorf("one that cannot be reached: %+v", got)
	}
}
