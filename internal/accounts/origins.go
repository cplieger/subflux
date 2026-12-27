package accounts

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/cplieger/access"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/formschema"
)

const msgOrigin = "must be an https origin with a domain host and no path, such as https://subflux.example or https://localhost:8374"

// parseOrigins reads passkey_origins: each entry an origin passkeys run at,
// and together one relying party, the host every other host equals or is a
// subdomain of, so the list's order never changes it. It answers the
// origins as a browser serializes them, their hosts in list order, and the
// RP ID, empty for an empty list. Paths are section-relative.
func parseOrigins(entries []string) (origins, hosts []string, rpID string, errs []formschema.FieldError) {
	for i, e := range entries {
		o, code, msg := parseOrigin(e)
		if msg != "" {
			errs = append(errs, formschema.FieldError{Path: fmt.Sprintf("%s[%d]", keyPasskeyOrigins, i), Code: code, Message: msg})
			continue
		}
		origins, hosts = append(origins, o.String()), append(hosts, o.Host())
	}
	if len(errs) > 0 || len(entries) == 0 {
		return nil, nil, "", errs
	}
	rpID, ok := sharedHost(hosts)
	if !ok {
		return nil, nil, "", []formschema.FieldError{{Path: keyPasskeyOrigins, Code: errcode.FieldMalformed, Message: "every origin's host must equal one of them or be its subdomain, such as subflux.example and app.subflux.example"}}
	}
	if _, err := webauthn.New(rpConfig(rpID, origins)); err != nil {
		return nil, nil, "", []formschema.FieldError{{Path: keyPasskeyOrigins, Code: errcode.FieldMalformed, Message: fmt.Sprintf("the shared host %s is not a domain passkeys can use; name one such as subflux.example", rpID)}}
	}
	return origins, hosts, rpID, nil
}

// parseOrigin reads one entry; a non-empty message refuses it with code. Its host
// passes the logged-value rule as soon as the entry parses as a URL, before
// the origin rules, since that host may become the RP ID the security log
// records.
func parseOrigin(entry string) (o access.Origin, code errcode.Code, msg string) {
	u, err := url.Parse(entry)
	if err != nil {
		return access.Origin{}, errcode.FieldMalformed, msgOrigin
	}
	if code, msg = checkLogged(u.Hostname(), hostBound); msg != "" {
		return access.Origin{}, code, msg
	}
	o, err = access.ParseOrigin(entry)
	if err != nil {
		return access.Origin{}, errcode.FieldMalformed, msgOrigin
	}
	if _, err := netip.ParseAddr(o.Host()); err == nil {
		return access.Origin{}, errcode.FieldMalformed, "must name a domain host: passkeys never run at an IP address"
	}
	if o.Scheme() == "http" {
		return access.Origin{}, errcode.FieldMalformed, "must use https: passkeys never run over plain http, localhost included"
	}
	if !authorityHost(o.Host()) {
		return access.Origin{}, errcode.FieldMalformed, "must name its host as ASCII letters, digits, hyphens and dots"
	}
	return o, "", ""
}

// sharedHost is the one host of hosts that every other equals or is a
// subdomain of.
func sharedHost(hosts []string) (string, bool) {
	for _, h := range hosts {
		if !slices.ContainsFunc(hosts, func(o string) bool { return o != h && !strings.HasSuffix(o, "."+h) }) {
			return h, true
		}
	}
	return "", false
}

// ConfiguredHosts is the hosts c names subflux by, in httpserver.CanonicalHost
// form: each passkey origin's and, while OIDC is on, the redirect URL's.
func ConfiguredHosts(c Config) []string {
	cfg := c.get()
	hosts := slices.Clone(cfg.hosts)
	if cfg.oidcEnabled {
		hosts = append(hosts, callbackHost(cfg.redirect))
	}
	return hosts
}

// callbackHost is httpserver.CanonicalHost of redirect's host, or empty when
// redirect does not parse or its host is refused.
func callbackHost(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return ""
	}
	return httpserver.CanonicalHost(u.Host)
}
