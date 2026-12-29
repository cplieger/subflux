package accounts

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/go/sealed/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/number"
)

const (
	testPassword = "correct horse battery staple 42"
	home         = "https://subflux.example.com"
)

type droppedCount struct{ n int }

func (d *droppedCount) IncAuthEventsDropped() { d.n++ }

// rig is a service over a file of its own.
type rig struct {
	*Service
	t    *testing.T
	db   *sqlitestore.DB
	http *http.Client // to the login service
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, http: http.DefaultClient}
	keys, err := sealed.OpenKeyFile(t.Context(), filepath.Join(t.TempDir(), "keys", "key"))
	r.must(err)
	r.must(keys.Create(t.Context()))
	t.Cleanup(func() { _ = keys.Close() })
	sections, err := NewSettings(keys.Sealer())
	r.must(err)
	set, err := sqlitestore.Create(t.Context(), sqlitestore.Config{
		Dir: filepath.Join(t.TempDir(), "live"), Version: "test",
		Files: []sqlitestore.File{{Name: "accounts", Parts: []sqlitestore.Part{accessdb.Part(), sections.All.Part()}}},
	})
	r.must(err)
	t.Cleanup(func() { _ = set.Close(context.WithoutCancel(t.Context())) })
	r.db, err = set.DB("accounts")
	r.must(err)
	r.Service, err = New(t.Context(), Deps{
		DB: r.db, Settings: sections, Keys: keys.Sealer(), Resolver: func() clientaddr.Resolver { return clientaddr.New(nil) },
		Forwarder: func(netip.Addr) bool { return false }, Metrics: &droppedCount{}, Breach: http.DefaultClient,
		OIDC: &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) { return r.http.Do(q) })}, Logger: slog.New(slog.DiscardHandler),
	})
	r.must(err)
	t.Cleanup(func() { _ = r.shutdown(context.WithoutCancel(t.Context())) })
	return r
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.RequestURI = ""
	return f(r)
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

// found are what a rule has against a value, path and code in turn.
type found []string

func (f *found) Refuse(path string, code errcode.Code, _ ...string) {
	*f = append(*f, path, string(code))
}

func (f *found) RefuseRange(path string, _ errcode.Range, _ ...string) {
	*f = append(*f, path, string(errcode.FieldRange))
}

// setReach saves v and puts it in force, once its judge has nothing against it.
func (r *rig) setReach(v Reach) (stranded int, against found) {
	r.t.Helper()
	r.must(r.db.Save(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		if stranded, err = r.JudgeReach(ctx, tx, &against, v); err != nil || against != nil {
			return err
		}
		return put(ctx, tx, r.deps.Settings.Reach, v, nil)
	}))
	r.must(r.refresh(r.t.Context()))
	return stranded, against
}

func (r *rig) setSingleSignOn(v SingleSignOn, secret string) (against found) {
	r.t.Helper()
	r.must(r.db.Save(r.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		if _, err = r.JudgeSingleSignOn(ctx, tx, &against, v); err != nil || against != nil {
			return err
		}
		return put(ctx, tx, r.deps.Settings.SingleSignOn, v, map[string]settings.SecretChange{clientSecret: settings.Replace(masked.NewSecret(secret))})
	}))
	r.must(r.refresh(r.t.Context()))
	return against
}

func put[T any](ctx context.Context, tx *sqlitestore.Tx, s *settings.Section[T], v T, secrets map[string]settings.SecretChange) error {
	was, err := s.Get(ctx, tx)
	if err == nil {
		_, err = s.Set(ctx, tx, "ada", settings.Input[T]{Tag: was.Tag, Value: v, Secrets: secrets})
	}
	return err
}

// owner is the first person, who sets subflux up beside the server.
func (r *rig) owner() *access.User {
	r.t.Helper()
	_, err := r.account.SetupWithPassword(r.t.Context(), account.Client{
		Host: "127.0.0.1:8374", Peer: netip.MustParseAddr("127.0.0.1"), Direct: true, Secure: true,
	}, account.SetupPassword{Username: "ada@example.com", Password: access.NewSecret(testPassword)})
	r.must(err)
	return r.user("ada@example.com")
}

func (r *rig) user(name string) *access.User {
	r.t.Helper()
	u, ok, err := accesstest.Direct(r.store).UserByUsername(r.t.Context(), name)
	if err != nil || !ok {
		r.t.Fatalf("no user %s: %v", name, err)
	}
	return u
}

// person is somebody with a passkey of the address in force and nothing else.
func (r *rig) person(name string) {
	r.t.Helper()
	u, err := r.account.CreateUser(r.t.Context(), account.OutOfBand("test"), account.NewUser{Username: name, Rights: []string{access.RightView}})
	r.must(err)
	r.must(r.store.Update(r.t.Context(), func(tx account.Tx) error {
		return tx.CreatePasskey(r.t.Context(), &access.PasskeyCredential{UserID: u.ID, CredentialID: []byte(name), PublicKey: []byte{1}, RPID: relyingID(r.values.Load().Reach.Address), Name: "key", CreatedAt: time.Now()})
	}))
}

func TestStart(t *testing.T) {
	r := newRig(t)
	if got, want := r.values.Load().timeouts(), (access.SessionTimeouts{Idle: 30 * time.Minute, TrustedIdle: 7 * 24 * time.Hour}); got != want {
		t.Errorf("a session lasts %+v, want %+v", got, want)
	}
	if u := r.owner(); !u.Owner || !u.Enabled {
		t.Errorf("the first person: %+v, want an owner", u)
	}
	rules := r.rules(r.values.Load(), nil)
	if _, all := rules.SessionCaps(t.Context(), account.Client{}, access.MethodOIDC); all != 24*time.Hour {
		t.Errorf("a sign-in by the login service lasts %v in all, want 24 h", all)
	}
	if idle, all := rules.SessionCaps(t.Context(), account.Client{}, access.MethodPassword); idle != 0 || all != 0 {
		t.Errorf("one by password: %v, %v; want no limit of its own", idle, all)
	}
}

func TestSetupFromElsewhereNeedsTheCode(t *testing.T) {
	r := newRig(t)
	c := account.Client{Host: "subflux.example.com", Peer: netip.MustParseAddr("203.0.113.9"), Direct: true, Secure: true}
	if _, err := r.account.SetupWithPassword(t.Context(), c, account.SetupPassword{Username: "eve@example.com", Password: access.NewSecret(testPassword)}); err == nil {
		t.Error("somebody from the internet sets subflux up without the code of the start")
	}
}

func TestChecks(t *testing.T) {
	r := newRig(t)
	on := SingleSignOn{Enabled: true, Issuer: "https://login.example.com", ClientID: "subflux", ProviderName: "Authelia"}
	sso := func(change func(*SingleSignOn)) SingleSignOn {
		v := on
		change(&v)
		return v
	}
	for name, c := range map[string]struct {
		check func(settings.Findings)
		want  found
	}{
		"times as they start": {func(f settings.Findings) { checkSignIn(f, r.values.Load().SignIn) }, nil},
		"a session of 4 minutes": {func(f settings.Findings) {
			checkSignIn(f, SignIn{IdleMs: number.Of(4 * time.Minute), TrustedIdleMs: number.Of(time.Hour)})
		}, found{"idle_ms", "range"}},
		"a trusted device for 91 days": {func(f settings.Findings) {
			checkSignIn(f, SignIn{IdleMs: number.Of(5 * time.Minute), TrustedIdleMs: number.Of(91 * 24 * time.Hour)})
		}, found{"trusted_idle_ms", "range"}},
		"off and empty": {func(f settings.Findings) { checkSingleSignOn(f, SingleSignOn{}) }, nil},
		"on and whole":  {func(f settings.Findings) { checkSingleSignOn(f, on) }, nil},
		"on and empty":  {func(f settings.Findings) { checkSingleSignOn(f, SingleSignOn{Enabled: true}) }, found{"issuer", "required", "client_id", "required", "provider_name", "required"}},
		"an issuer in clear": {func(f settings.Findings) {
			checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.Issuer = "http://login.example.com" }))
		}, found{"issuer", "malformed"}},
		"one beside it in clear": {func(f settings.Findings) {
			checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.Issuer = "http://127.0.0.1:9091" }))
		}, nil},
		"an issuer with a query": {func(f settings.Findings) { checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.Issuer += "?" })) }, found{"issuer", "malformed"}},
		"a client id that turns text": {func(f settings.Findings) {
			checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.ClientID = "a\u202eb" }))
		}, found{"client_id", "malformed"}},
		"accounts for everybody": {func(f settings.Findings) { checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.AutoProvision = true })) }, found{"allowed_groups", "required"}},
		"accounts for a group": {func(f settings.Findings) {
			checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.AutoProvision, v.AllowedGroups = true, []string{"tv"} }))
		}, nil},
		"a group twice": {func(f settings.Findings) {
			checkSingleSignOn(f, sso(func(v *SingleSignOn) { v.AllowedGroups = []string{"tv", "tv"} }))
		}, found{"allowed_groups[1]", "malformed"}},
		"no address": {func(f settings.Findings) { checkReach(f, Reach{}) }, nil},
		"an address with names": {func(f settings.Findings) {
			checkReach(f, Reach{Address: home, Names: []string{"nas.lan", "nas.lan:8443"}, TrustedProxies: []string{"172.18.0.2", "2001:db8::2"}})
		}, nil},
		"an address in clear":           {func(f settings.Findings) { checkReach(f, Reach{Address: "http://subflux.example.com"}) }, found{"address", "malformed"}},
		"an address with a path":        {func(f settings.Findings) { checkReach(f, Reach{Address: home + "/"}) }, found{"address", "malformed"}},
		"a name that is none":           {func(f settings.Findings) { checkReach(f, Reach{Names: []string{"nas.lan", "a b"}}) }, found{"names[1]", "malformed"}},
		"everybody as a proxy":          {func(f settings.Findings) { checkReach(f, Reach{TrustedProxies: []string{"0.0.0.0/0"}}) }, found{"trusted_proxies[0]", "proxy_is_network"}},
		"thirty-three names, one digit": {func(f settings.Findings) { checkReach(f, Reach{Names: slices.Repeat([]string{"a"}, maxEntries+1)}) }, found{"names", "range"}},
	} {
		t.Run(name, func(t *testing.T) {
			var got found
			c.check(&got)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}

// TestANewAddressEndsPasskeys: whoever has nothing else is counted, and an owner
// with a password is not.
func TestANewAddressEndsPasskeys(t *testing.T) {
	r := newRig(t)
	r.owner()
	if n, against := r.setReach(Reach{Address: home}); n != 0 || against != nil {
		t.Fatalf("the first address: %d, %q", n, against)
	}
	r.person("ben@example.com")
	r.person("cem@example.com")
	if n, against := r.setReach(Reach{Address: home, Names: []string{"nas.lan"}}); n != 0 || against != nil {
		t.Errorf("a further name: %d, %q; want nobody hit", n, against)
	}
	if n, against := r.setReach(Reach{Address: "https://subs.example.net", Names: []string{"subflux.example.com"}}); n != 2 || against != nil {
		t.Errorf("another address: %d, %q; want 2 people without a way in", n, against)
	}
	if got := r.passkeys.get(r.values.Load()).ID(); got != "subs.example.net" {
		t.Errorf("passkeys are of %q now", got)
	}
}

// TestTrustedProxies: a proxy is named by its one address, in its one spelling.
func TestTrustedProxies(t *testing.T) {
	for entry, want := range map[string]errcode.Code{
		"172.18.0.7": "", "2001:db8::7": "",
		"172.18.0.0/16": CodeProxyNetwork, " 172.18.0.0/16": CodeProxyNetwork, "2001:db8::/64": CodeProxyNetwork, "0.0.0.0/0": CodeProxyNetwork,
		"172.18.0.7/32": errcode.FieldMalformed, " 172.18.0.7": errcode.FieldMalformed, "::ffff:172.18.0.7": errcode.FieldMalformed, "2001:DB8::7": errcode.FieldMalformed,
		"0.0.0.0": errcode.FieldMalformed, "proxy": errcode.FieldMalformed, "": errcode.FieldMalformed,
	} {
		var against found
		checkReach(&against, Reach{TrustedProxies: []string{entry}})
		if want == "" && against != nil || want != "" && (len(against) < 2 || against[0] != "trusted_proxies[0]" || !slices.Contains(against, string(want))) {
			t.Errorf("%q: %q, want %q", entry, against, want)
		}
	}
}

// TestApplyTakesWhatItIsGiven: the settings in force are those the caller has read,
// not those a later save has put in their place since.
func TestApplyTakesWhatItIsGiven(t *testing.T) {
	r := newRig(t)
	r.owner()
	r.setReach(Reach{Address: home})
	was := *r.values.Load()
	r.must(r.db.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		return put(ctx, tx, r.deps.Settings.Reach, Reach{Address: "https://later.example"}, nil)
	}))
	r.must(r.Apply(t.Context(), &was))
	if got := r.values.Load().Reach.Address; got != home {
		t.Errorf("in force is %q, want %q", got, home)
	}
}

// TestRulesInsideASave: a write goes by the settings it finds in its own transaction, and
// asks no login service while everybody else waits for it.
func TestRulesInsideASave(t *testing.T) {
	r := newRig(t)
	r.owner()
	r.setReach(Reach{Address: home})
	r.http = &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
		t.Errorf("a save asks %s", q.URL)
		return nil, errors.New("nobody is there")
	})}
	const later = "https://later.example"
	r.must(r.db.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := put(ctx, tx, r.deps.Settings.Reach, Reach{Address: later}, nil); err != nil {
			return err
		}
		if err := put(ctx, tx, r.deps.Settings.SingleSignOn, SingleSignOn{Enabled: true, Issuer: "https://login.example", ClientID: "subflux", ProviderName: "Authelia"}, map[string]settings.SecretChange{clientSecret: settings.Replace(masked.NewSecret("test-key"))}); err != nil {
			return err
		}
		inside, err := r.inForce(ctx, accessdb.In(tx))
		if err != nil || inside.HTTPSOrigin != later {
			t.Errorf("inside the save the address is %q, %v; want %q", inside.HTTPSOrigin, err, later)
		}
		return nil
	}))
	if outside, err := r.inForce(t.Context(), nil); err != nil || outside.HTTPSOrigin != home {
		t.Errorf("before the save is put in force the address is %q, %v; want %q", outside.HTTPSOrigin, err, home)
	}
}

func TestSingleSignOnNeedsAnAddress(t *testing.T) {
	r := newRig(t)
	r.owner()
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{})
	r.http = idp.Client()
	on := SingleSignOn{Enabled: true, Issuer: idp.Issuer(), ClientID: idp.ClientID(), ProviderName: "Authelia"}
	if against := r.setSingleSignOn(on, idp.ClientSecret()); !slices.Equal(against, found{"enabled", string(CodeAddressMissing)}) {
		t.Errorf("switched on without an address: %q", against)
	}
	r.setReach(Reach{Address: home})
	if against := r.setSingleSignOn(on, idp.ClientSecret()); against != nil {
		t.Fatalf("switched on: %q", against)
	}
	p := r.provider(t.Context())
	if p == nil {
		t.Fatal("no login service")
	}
	if mode, set, err := r.account.SSO(t.Context()); err != nil || !set || mode != account.SSOForLinked {
		t.Errorf("how it is used: %v, %v, %v; want for linked people alone", mode, set, err)
	}
	if r.provider(t.Context()) != p {
		t.Error("each use asks the login service anew")
	}
	if _, against := r.setReach(Reach{}); !slices.Equal(against, found{"address", "required"}) {
		t.Errorf("the address taken away under it: %q", against)
	}
	if got := r.values.Load().Secrets(); len(got) != 1 || got[0].Reveal() != idp.ClientSecret() {
		t.Errorf("%d secrets to keep out of the log, want the client's", len(got))
	}
	// What an owner has chosen since stays.
	r.must(r.account.ApplySSO(t.Context(), account.OutOfBand("test"), account.SSOAlongside))
	r.must(r.refresh(t.Context()))
	if mode, _, err := r.account.SSO(t.Context()); err != nil || mode != account.SSOAlongside {
		t.Errorf("how it is used after an owner's choice: %v, %v", mode, err)
	}
}

func TestRightsAreAccepted(t *testing.T) {
	var names []string
	for _, right := range newRig(t).account.Rights() {
		names = append(names, right.Name)
		if right.Label == "" || right.Allows == "" {
			t.Errorf("%s has no words for the form", right.Name)
		}
	}
	want := []string{"view", "watch", "get_subtitles", "delete_subtitles", "settings", "connections", "users", "api_keys"}
	if !slices.Equal(names, want) {
		t.Errorf("the rights: %q, want %q", names, want)
	}
}

// TestReachAnswers: which requests a new list of names would still let in.
func TestReachAnswers(t *testing.T) {
	r := Reach{Address: "https://subflux.example", Names: []string{"nas", "tv.example:8443"}}
	for host, want := range map[string]bool{
		"subflux.example": true, "subflux.example:443": true, "nas": true, "nas:9000": true, "tv.example:8443": true, "tv.example": true,
		"192.0.2.7": true, "192.0.2.7:9000": true, "[2001:db8::1]:9000": true, "localhost": true,
		"other.example": false, "": false,
	} {
		if got := r.Answers(host); got != want {
			t.Errorf("Answers(%q) = %v, want %v", host, got, want)
		}
	}
}
