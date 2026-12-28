// Package accounts is the one place subflux composes the access library: how
// people sign in and how subflux is reached, as sections of the accounts' file,
// and the service over them.
package accounts

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cplieger/access"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/go/sealed/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/number"
)

// SignIn is how long a sign-in lasts and what a new password is held against.
type SignIn struct {
	CheckBreached bool `json:"check_breached_passwords"`
	// IdleMs is how long a session lasts since its last use.
	IdleMs number.Ms `json:"idle_ms"`
	// TrustedIdleMs is the same for a device its user called trusted.
	TrustedIdleMs number.Ms `json:"trusted_idle_ms"`
}

// SingleSignOn is the login service people may come by.
type SingleSignOn struct {
	Issuer        string   `json:"issuer"`
	ClientID      string   `json:"client_id"`
	ProviderName  string   `json:"provider_name"`
	AllowedGroups []string `json:"allowed_groups"`
	Enabled       bool     `json:"enabled"`
	AutoProvision bool     `json:"auto_provision"`
}

// Reach is how subflux is reached besides by its bare address, which always
// answers.
type Reach struct {
	// Address is the one address people use, "https://subflux.example.com",
	// or empty. Passkeys and single sign-on hang on it.
	Address string `json:"address"`
	// Names are further host names it answers for, each with an optional port.
	Names []string `json:"names"`
	// TrustedProxies are the proxies in front, each by its one address: in a
	// network every machine could claim to be anybody.
	TrustedProxies []string `json:"trusted_proxies"`
}

// Hosts are the names of r beside the bare address, the one of its address among
// them, as httpserver compares them.
func (r *Reach) Hosts() []string {
	var out []string
	for _, n := range append(slices.Clone(r.Names), hostOf(r.Address)) {
		if h := httpserver.CanonicalHost(n); h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// Answers reports whether a request for host is let in under r. The bare address
// always is.
func (r Reach) Answers(host string) bool {
	name := httpserver.CanonicalHost(host)
	if loopback(name) {
		return true
	}
	_, err := netip.ParseAddr(strings.Trim(name, "[]"))
	return err == nil || slices.Contains(r.Hosts(), name)
}

// The fields a finding names in more than one place.
const (
	fieldAddress = "address"
	fieldEnabled = "enabled"
	fieldGroups  = "allowed_groups"
	fieldProxies = "trusted_proxies"
)

const (
	clientSecret = "client_secret"
	callbackPath = "/api/auth/oidc/callback"
	// groupsClaim is the claim SingleSignOn.AllowedGroups is held against.
	groupsClaim = "groups"

	maxURL       = 255 // keeps the sealed flow cookie near 2 KB
	maxNameRunes = 64
	maxEntries   = 32
	maxGroup     = 255
)

var (
	idleRange    = between(5*time.Minute, 24*time.Hour)
	trustedRange = between(time.Hour, 90*24*time.Hour)
)

func between(low, high time.Duration) errcode.Range {
	return errcode.Range{Min: new(low.Milliseconds()), Max: new(high.Milliseconds()), Of: errcode.RangeValue}
}

// Settings are the sections of the accounts' file.
type Settings struct {
	All          *settings.Settings
	SignIn       *settings.Section[SignIn]
	SingleSignOn *settings.Section[SingleSignOn]
	Reach        *settings.Section[Reach]
}

// NewSettings puts the sections together; s seals their secret.
func NewSettings(s *sealed.Sealer) (*Settings, error) {
	c := &Settings{
		SignIn: &settings.Section[SignIn]{
			Name: "sign_in",
			Default: func() SignIn {
				return SignIn{IdleMs: number.Of(30 * time.Minute), TrustedIdleMs: number.Of(7 * 24 * time.Hour)}
			},
			Check: checkSignIn,
		},
		SingleSignOn: &settings.Section[SingleSignOn]{
			Name: "single_sign_on", Local: true, Check: checkSingleSignOn,
			Default: func() SingleSignOn { return SingleSignOn{AllowedGroups: []string{}} },
			Secrets: []settings.Secret{{Name: clientSecret, For: []string{"issuer", "client_id"}}},
		},
		Reach: &settings.Section[Reach]{
			Name: "reach", Local: true, Check: checkReach,
			Default: func() Reach { return Reach{Names: []string{}, TrustedProxies: []string{}} },
		},
	}
	all, err := settings.New(appName, s, c.SignIn, c.SingleSignOn, c.Reach)
	if err != nil {
		return nil, errtext.Errorf("could not put the sign-in settings together: %w", err)
	}
	c.All = all
	return c, nil
}

// Values are the settings as they are stored, read as one.
type Values struct {
	secret masked.Secret
	SSO    SingleSignOn
	Reach  Reach
	SignIn SignIn
}

// Read reads all sections through q.
func (c *Settings) Read(ctx context.Context, q sqlitestore.Queryer) (v Values, err error) {
	signIn, err := c.SignIn.Get(ctx, q)
	if err != nil {
		return v, err
	}
	sso, err := c.SingleSignOn.Get(ctx, q)
	if err != nil {
		return v, err
	}
	reach, err := c.Reach.Get(ctx, q)
	if err != nil {
		return v, err
	}
	secret, _, err := c.SingleSignOn.Secret(ctx, q, clientSecret)
	return Values{SignIn: signIn.Value, SSO: sso.Value, Reach: reach.Value, secret: secret}, err
}

// Secrets are the values no log line may show.
func (v *Values) Secrets() []masked.Secret {
	if v.secret.IsZero() {
		return nil
	}
	return []masked.Secret{v.secret}
}

func (v *Values) timeouts() access.SessionTimeouts {
	return access.SessionTimeouts{Idle: v.SignIn.IdleMs.Duration(), TrustedIdle: v.SignIn.TrustedIdleMs.Duration()}
}

// singleSignOn reports whether people can come by the login service.
func (v *Values) singleSignOn() bool {
	return v.SSO.Enabled && v.Reach.Address != "" && !v.secret.IsZero()
}

// redirect is where the login service sends people back to.
func (v *Values) redirect() string { return v.Reach.Address + callbackPath }

func checkSignIn(f settings.Findings, v SignIn) {
	inRange(f, "idle_ms", v.IdleMs, idleRange)
	inRange(f, "trusted_idle_ms", v.TrustedIdleMs, trustedRange)
}

func inRange(f settings.Findings, path string, n number.Ms, r errcode.Range) {
	if int64(n) < *r.Min || int64(n) > *r.Max {
		f.RefuseRange(path, r, path)
	}
}

func checkSingleSignOn(f settings.Findings, v SingleSignOn) {
	// text refuses an empty value while single sign-on is on, and a wrong one always.
	text := func(path, value string, ok func(string) bool) {
		switch {
		case value == "" && v.Enabled:
			f.Refuse(path, errcode.FieldRequired, path, fieldEnabled)
		case value != "" && (len(value) > maxURL || !ok(value)):
			f.Refuse(path, errcode.FieldMalformed, path)
		}
	}
	text("issuer", v.Issuer, issuerURL)
	text("client_id", v.ClientID, func(s string) bool { return !unsafe(s) })
	text("provider_name", v.ProviderName, func(s string) bool {
		name, err := access.NormalizeDisplayName(s, maxNameRunes)
		return err == nil && name == s
	})
	entries(f, fieldGroups, v.AllowedGroups, func(g string) bool { return len(g) <= maxGroup && !unsafe(g) })
	if v.AutoProvision && len(v.AllowedGroups) == 0 {
		// Else every identity the login service knows gets an account.
		f.Refuse(fieldGroups, errcode.FieldRequired, fieldGroups, "auto_provision")
	}
}

// entries refuses an empty, a wrong and a repeated entry of a list, and a list
// too long.
func entries(f settings.Findings, path string, all []string, ok func(string) bool) {
	if len(all) > maxEntries {
		f.RefuseRange(path, errcode.Range{Max: new(int64(maxEntries)), Of: errcode.RangeItems}, path)
		return
	}
	for i, e := range all {
		if e == "" || !ok(e) || slices.Contains(all[:i], e) {
			f.Refuse(fmt.Sprintf("%s[%d]", path, i), errcode.FieldMalformed, path)
		}
	}
}

func checkReach(f settings.Findings, v Reach) {
	if v.Address != "" && !publicOrigin(v.Address) {
		f.Refuse(fieldAddress, errcode.FieldMalformed, fieldAddress)
	}
	entries(f, "names", v.Names, authorityHost)
	entries(f, fieldProxies, v.TrustedProxies, func(string) bool { return true })
	refused := refusedProxies(v.TrustedProxies)
	for i, e := range v.TrustedProxies {
		code := proxyWrong(e)
		if code == "" && slices.Contains(refused, i) {
			code = errcode.FieldMalformed
		}
		if code != "" {
			f.Refuse(fmt.Sprintf("%s[%d]", fieldProxies, i), code, fieldProxies)
		}
	}
}

// proxyWrong is what is wrong with e as the one address of a proxy, "" for nothing.
// Another spelling of an address, such as with a /32, is refused too, so that no
// spelling gets around what looks for one.
func proxyWrong(e string) errcode.Code {
	if a, err := netip.ParseAddr(e); err == nil && a.String() == e && !a.Is4In6() && !a.IsUnspecified() {
		return ""
	}
	if p, err := netip.ParsePrefix(strings.TrimSpace(e)); err == nil && !p.IsSingleIP() {
		return CodeProxyNetwork
	}
	return errcode.FieldMalformed
}

// refusedProxies are the places of the entries httpserver takes for no proxy:
// malformed ones, and networks that hold everybody.
func refusedProxies(entries []string) []int {
	set, refused := httpserver.NewTrustedProxies(context.Background(), entries, slog.New(slog.DiscardHandler))
	set.Close()
	return refused
}

func unsafe(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, textsafe.IsUnsafeSingleLine)
}

func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || err == nil && ip.IsLoopback()
}

// issuerURL is OpenID Connect Discovery's rule for an issuer (section 4.1):
// https, or http on a loopback host, with no query and no fragment.
func issuerURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && u.Opaque == "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && !strings.Contains(raw, "#") &&
		!unsafe(raw) && (u.Scheme == "https" || u.Scheme == "http" && loopback(u.Hostname()))
}

// publicOrigin reports whether raw is an https origin as a browser writes it,
// by a name httpserver can answer for.
func publicOrigin(raw string) bool {
	o, err := access.ParseOrigin(raw)
	return err == nil && o.String() == raw && o.Scheme() == "https" && len(raw) <= maxURL && authorityHost(hostOf(raw))
}

// hostOf is the host of an origin, with its port.
func hostOf(origin string) string { return strings.TrimPrefix(origin, "https://") }

// authorityHost reports whether httpserver can answer for host.
func authorityHost(host string) bool {
	name := httpserver.CanonicalHost(host)
	if name == "" {
		return false
	}
	_, refused := httpserver.NewAuthorities(nil, []string{"https://" + name})
	return len(refused.Aliases) == 0
}
