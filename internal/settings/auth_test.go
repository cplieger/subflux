package settings

import (
	"testing"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/formschema"
)

func onlyError(t *testing.T, errs []formschema.FieldError, path string) {
	t.Helper()
	if len(errs) != 1 || errs[0].Path != path {
		t.Errorf("errors %v, want one at %s", errs, path)
	}
}

func TestSaveRefusesDisableAuthChange(t *testing.T) {
	t.Run("a first Save from Unconfigured", func(t *testing.T) {
		path := fixture(t, "")
		s := serve(path, nil, nil)
		_, errs, err := save(t, s, "auth: {disable_auth: true}\n"+validLanguages)
		if err != nil {
			t.Fatal(err)
		}
		onlyError(t, errs, "auth.disable_auth")
		if s.Snapshot().Mode() != Unconfigured {
			t.Errorf("mode %v, want Unconfigured after the refusal", s.Snapshot().Mode())
		}
		if _, errs, err := save(t, s, "auth: {disable_auth: false}\n"+validLanguages); err != nil || errs != nil {
			t.Errorf("Save keeping it false = %v, %v; want it committed", errs, err)
		}
	})
	t.Run("a stored unparsable value counts as false", func(t *testing.T) {
		s := serve(fixture(t, "auth: {disable_auth: maybe}\n"+validLanguages), nil, nil)
		if s.Snapshot().Mode() != Failed {
			t.Fatalf("mode %v, want Failed", s.Snapshot().Mode())
		}
		_, errs, err := save(t, s, "auth: {disable_auth: true}\n"+validLanguages)
		if err != nil {
			t.Fatal(err)
		}
		onlyError(t, errs, "auth.disable_auth")
		if _, errs, err := save(t, s, "auth: {disable_auth: false}\n"+validLanguages); err != nil || errs != nil {
			t.Errorf("Save of false = %v, %v; want it committed", errs, err)
		}
	})
	t.Run("the stored value is read alone, beside a broken key", func(t *testing.T) {
		s := serve(fixture(t, "auth: {disable_auth: true, bogus: 1}\n"+validLanguages), nil, nil)
		_, errs, err := save(t, s, "auth: {disable_auth: false}\n"+validLanguages)
		if err != nil {
			t.Fatal(err)
		}
		onlyError(t, errs, "auth.disable_auth")
		if _, errs, err := save(t, s, "auth: {disable_auth: true}\n"+validLanguages); err != nil || errs != nil {
			t.Errorf("Save repairing the section and keeping true = %v, %v; want it committed", errs, err)
		}
	})
	t.Run("a stored value kept in another spelling", func(t *testing.T) {
		s := serve(fixture(t, "auth: {disable_auth: True}\n"+validLanguages), nil, nil)
		if _, errs, err := save(t, s, "auth: {disable_auth: true}\n"+validLanguages); err != nil || errs != nil {
			t.Errorf("Save of true over a stored True = %v, %v; want it committed", errs, err)
		}
	})
	t.Run("a stored reference is read expanded", func(t *testing.T) {
		t.Setenv("SUBFLUX_BYPASS", "true")
		s := serve(fixture(t, "auth: {disable_auth: '${SUBFLUX_BYPASS}'}\n"+validLanguages), nil, nil)
		if auth, ok := s.Snapshot().Auth(); !ok || !accounts.BypassEnabled(auth) {
			t.Fatalf("Auth() bypass %v, %v; want the expanded true", accounts.BypassEnabled(auth), ok)
		}
		if _, errs, err := s.Save(t.Context(), s.Snapshot().Document(), s.Snapshot().Revision()); err != nil || errs != nil {
			t.Errorf("Save(Document()) = %v, %v; want it committed", errs, err)
		}
		_, errs, err := save(t, s, "auth: {disable_auth: false}\n"+validLanguages)
		if err != nil {
			t.Fatal(err)
		}
		onlyError(t, errs, "auth.disable_auth")
	})
}

func TestPublicURLHostsAdmitted(t *testing.T) {
	const listed = "server: {allowed_hosts: [a.example]}\nauth: {passkey_origins: ['https://nas.example']}\n" + validLanguages
	check := func(t *testing.T, snap Snapshot) {
		t.Helper()
		a, ok := snap.Active()
		if !ok {
			errs, _ := snap.Failure()
			t.Fatalf("mode %v %v, want Active", snap.Mode(), errs)
		}
		if !admits(a.Server, "nas.example") || !admits(a.Server, "a.example") || !baseHosts(a.Server) {
			t.Error("the passkey origin's host is not admitted beside the listed alias")
		}
	}
	t.Run("Load", func(t *testing.T) { check(t, loadText(t, listed)) })
	t.Run("a Save", func(t *testing.T) {
		s := serve(fixture(t, validLanguages), nil, nil)
		if _, errs, err := save(t, s, listed); err != nil || errs != nil {
			t.Fatalf("Save = %v, %v; want it committed", errs, err)
		}
		check(t, s.Snapshot())
	})
}

func TestFailedKeepsParsedAuth(t *testing.T) {
	t.Run("a valid auth section beside a broken one", func(t *testing.T) {
		snap := loadText(t, "auth: {password_login: false}\nbogus: 1\n"+validLanguages)
		if snap.Mode() != Failed {
			t.Fatalf("mode %v, want Failed", snap.Mode())
		}
		auth, ok := snap.Auth()
		if !ok || accounts.MethodRecord(auth).PasswordLogin {
			t.Errorf("Auth() = password %v, %v; want the parsed section, password sign-in off", accounts.MethodRecord(auth).PasswordLogin, ok)
		}
	})
	t.Run("a broken auth section", func(t *testing.T) {
		snap := loadText(t, "auth: {password_login: false, session_idle_timeout: 1s}\n"+validLanguages)
		auth, ok := snap.Auth()
		if ok || accounts.MethodRecord(auth) != accounts.MethodRecord(accounts.Config{}) {
			t.Errorf("Auth() = %+v, %v; want the defaults, false", accounts.MethodRecord(auth), ok)
		}
	})
	t.Run("a tag-refused auth section", func(t *testing.T) {
		snap := loadText(t, "auth: {password_login: !!bool false}\n"+validLanguages)
		auth, ok := snap.Auth()
		if ok || !accounts.MethodRecord(auth).PasswordLogin {
			t.Errorf("Auth() = password %v, %v; want the defaults, false", accounts.MethodRecord(auth).PasswordLogin, ok)
		}
	})
	t.Run("a root failure", func(t *testing.T) {
		auth, ok := loadText(t, "- auth\n").Auth()
		if ok || accounts.MethodRecord(auth) != accounts.MethodRecord(accounts.Config{}) {
			t.Errorf("Auth() = %+v, %v; want the defaults, false", accounts.MethodRecord(auth), ok)
		}
	})
	t.Run("Unconfigured runs the defaults", func(t *testing.T) {
		auth, ok := Load(fixture(t, ""), Registries{}).Auth()
		if !ok || accounts.MethodRecord(auth) != accounts.MethodRecord(accounts.Config{}) {
			t.Errorf("Auth() = %+v, %v; want the defaults, true", accounts.MethodRecord(auth), ok)
		}
	})
	t.Run("the zero Snapshot", func(t *testing.T) {
		if _, ok := (Snapshot{}).Auth(); ok {
			t.Error("the zero Snapshot's Auth() is true")
		}
	})
}

// TestFileAuthIsTheSectionAsParsed: FileAuth keeps a section Boot refused,
// and reads a section that failed to parse, or no file, as the defaults.
func TestFileAuthIsTheSectionAsParsed(t *testing.T) {
	const bypass = "auth: {disable_auth: true}\n" + validLanguages
	t.Run("an Active section", func(t *testing.T) {
		if !accounts.BypassEnabled(loadText(t, bypass).FileAuth()) {
			t.Error("FileAuth() lost disable_auth: true")
		}
	})
	t.Run("a section Boot refused", func(t *testing.T) {
		b := boot(t, bypass, refusing, acceptAuth)
		if err := b.svc.Boot(t.Context()); err != nil {
			t.Fatalf("Boot = %v", err)
		}
		snap := b.svc.Snapshot()
		if _, ok := snap.Auth(); ok || !accounts.BypassEnabled(snap.FileAuth()) {
			t.Error("FileAuth() lost the values of a section Boot refused")
		}
	})
	t.Run("a section that failed to parse", func(t *testing.T) {
		if accounts.BypassEnabled(loadText(t, "auth: {password_login: nope, disable_auth: true}\n"+validLanguages).FileAuth()) {
			t.Error("FileAuth() of a section that failed to parse is not the defaults")
		}
	})
	t.Run("no file", func(t *testing.T) {
		if accounts.MethodRecord(Load(fixture(t, ""), Registries{}).FileAuth()) != accounts.MethodRecord(accounts.Config{}) {
			t.Error("FileAuth() with no file is not the defaults")
		}
	})
	t.Run("the zero Snapshot", func(t *testing.T) {
		if accounts.MethodRecord((Snapshot{}).FileAuth()) != accounts.MethodRecord(accounts.Config{}) {
			t.Error("the zero Snapshot's FileAuth() is not the defaults")
		}
	})
}

func TestLoggedValueThroughExpansion(t *testing.T) {
	t.Setenv("SUBFLUX_CLIENT", "a\xe9")
	snap := loadText(t, "auth: {oidc_client_id: '${SUBFLUX_CLIENT}'}\n"+validLanguages)
	errs, ok := snap.Failure()
	if !ok {
		t.Fatalf("mode %v, want Failed", snap.Mode())
	}
	onlyError(t, errs, "auth.oidc_client_id")
	if _, ok := snap.Auth(); ok {
		t.Error("Auth() kept a section holding invalid UTF-8")
	}
}
