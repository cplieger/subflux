package settings

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"strings"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/wirecodes"
	"go.yaml.in/yaml/v4"
)

const (
	formatJSON = "json"
	formatText = "text"
	levelInfo  = "info"
)

const (
	keyTrustedProxies = "trusted_proxies"
	keyAllowedHosts   = "allowed_hosts"
	keyLogLevel       = "log_level"
	keyLogFormat      = "log_format"
)

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug, levelInfo: slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
}

// serverSchema is the server section's form.
var serverSchema = formschema.Schema{Fields: []formschema.Field{
	{
		Key: keyTrustedProxies, Label: "Trusted proxies", Kind: formschema.StringList,
		Help: "Each reverse proxy's own IP address, whose forwarded client address is believed; never a range or the default gateway.",
	},
	{
		Key: keyAllowedHosts, Label: "Allowed hosts", Kind: formschema.StringList,
		Help: "Other host names the web interface answers to, each also named in its HTTPS certificate, which a save re-issues; it always answers IP addresses, localhost, the passkey origins' hosts and, while OIDC is on, the OIDC redirect URL's host.",
	},
	{
		Key: keyLogLevel, Label: "Log level", Kind: formschema.Enum,
		Enum: []string{"debug", levelInfo, "warn", "error"}, Default: levelInfo,
	},
	{
		Key: keyLogFormat, Label: "Log format", Kind: formschema.Enum,
		Enum: []string{formatJSON, formatText}, Default: formatJSON, Help: "Takes effect after a restart.",
	},
}}

// Server is the server section; its zero value trusts no proxy, has an empty
// authority list and no ops host, and logs at INFO in JSON.
type Server struct{ p *server }

type server struct {
	ops         *httpserver.HostPolicy
	authorities *httpserver.Authorities
	refusals    httpserver.AuthorityRefusals
	format      string
	proxies     []string
	allowed     []string
	aliases     []string
	level       slog.Level
}

// TrustedProxies answers a copy of the trusted_proxies entries as stored.
// httpserver.NewTrustedProxies is their one validator: settings refuses a
// Save it refuses (proxyRefusals), and a stored entry it refuses leaves the
// section in force, trusting no proxy.
func (s Server) TrustedProxies() []string {
	if s.p == nil {
		return nil
	}
	return slices.Clone(s.p.proxies)
}

// Authorities is the product listeners' authority list over AuthorityAliases,
// and the alias positions httpserver.NewAuthorities refused. The zero
// Server's is the empty list, which admits only IP literals and localhost.
func (s Server) Authorities() (*httpserver.Authorities, httpserver.AuthorityRefusals) {
	if s.p == nil {
		return httpserver.NewAuthorities(nil, nil)
	}
	return s.p.authorities, s.p.refusals
}

// AuthorityAliases is the owner aliases the authority list is built from:
// an https origin for each AllowedHosts entry, then for each host the auth
// section in force names, in that order.
func (s Server) AuthorityAliases() []string {
	if s.p == nil {
		return nil
	}
	return slices.Clone(s.p.aliases)
}

// OpsHosts is the ops listener's policy over the AllowedHosts entries alone,
// with no IP literal, localhost or loopback widening: a list with no entry
// admits no Host, and httpserver.ListenOps passes a request LoopbackRequest
// holds whatever it answers. The zero Server's is nil, which ListenOps reads as
// refusing every Host.
func (s Server) OpsHosts() *httpserver.HostPolicy {
	if s.p == nil {
		return nil
	}
	return s.p.ops
}

// AllowedHosts is the canonical hosts of the allowed_hosts entries
// CanonicalHost accepted, once each in file order, nil for none.
func (s Server) AllowedHosts() []string {
	if s.p == nil {
		return nil
	}
	return slices.Clone(s.p.allowed)
}

// LogLevel is the level the process logs at.
func (s Server) LogLevel() slog.Level {
	if s.p == nil {
		return slog.LevelInfo
	}
	return s.p.level
}

// LogFormat is json or text.
func (s Server) LogFormat() string {
	if s.p == nil {
		return formatJSON
	}
	return s.p.format
}

// Equal reports whether s and o hold the same proxies, allowed hosts, log
// level and log format; OpsHosts and Authorities follow from
// AllowedHosts and the auth section's hosts.
func (s Server) Equal(o Server) bool {
	return slices.Equal(s.TrustedProxies(), o.TrustedProxies()) && slices.Equal(s.AllowedHosts(), o.AllowedHosts()) &&
		s.LogLevel() == o.LogLevel() && s.LogFormat() == o.LogFormat()
}

// parseServer reads the server section, nil when absent. Each allowed_hosts
// entry CanonicalHost refuses, or whose alias httpserver.NewAuthorities
// refuses, is a field error at its index, so a parsed Server never runs a
// partial host list.
func parseServer(n *yaml.Node) (Server, []formschema.FieldError) {
	vals, errs := serverSchema.Decode(n)
	s := &server{proxies: vals.StringList(keyTrustedProxies)}
	hosts := vals.StringList(keyAllowedHosts)
	for i, e := range hosts {
		msg := ""
		switch h := httpserver.CanonicalHost(strings.TrimSpace(e)); {
		case h == "":
			msg = "must be a host name or address, with an optional port, such as nas.lan or nas.lan:8374"
		case aliasRefused(h):
			msg = "must be dot-separated labels of letters, digits and hyphens, none starting or ending with a hyphen, the last not a number such as 123 or 0x1f, because the HTTPS certificate names it"
		}
		if msg != "" {
			errs = append(errs, formschema.FieldError{Path: index(keyAllowedHosts, i), Code: errcode.FieldMalformed, Message: msg})
		}
	}
	s.level = logLevels[vals.String(keyLogLevel)]
	s.format = vals.String(keyLogFormat)
	if len(errs) > 0 {
		slices.SortStableFunc(errs, func(a, b formschema.FieldError) int {
			return fieldOrder(a.Path) - fieldOrder(b.Path)
		})
		return Server{}, formschema.Prefix("server", errs)
	}
	s.setHosts(hosts)
	return Server{s}, nil
}

// proxyMessage is the field error at a refused trusted_proxies entry.
const proxyMessage = "must be one IP address, the proxy's, never a range or the default gateway"

// proxyRefusals is a field error at each trusted_proxies entry
// httpserver.NewTrustedProxies refuses now: malformed, a range or one of the
// host's default gateway addresses. The set it builds is closed before it
// returns.
func proxyRefusals(ctx context.Context, entries []string) []formschema.FieldError {
	if len(entries) == 0 {
		return nil
	}
	set, refused := httpserver.NewTrustedProxies(ctx, entries, slog.New(slog.DiscardHandler))
	_ = set.Close()
	errs := make([]formschema.FieldError, 0, len(refused))
	for _, i := range refused {
		errs = append(errs, formschema.FieldError{Path: "server." + index(keyTrustedProxies, i), Code: errcode.FieldMalformed, Message: proxyMessage})
	}
	return errs
}

// fieldOrder is the schema position of the field a section-relative path
// names, so a section's errors read in form order.
func fieldOrder(path string) int {
	key, _, _ := strings.Cut(path, "[")
	return slices.IndexFunc(serverSchema.Fields, func(f formschema.Field) bool { return f.Key == key })
}

// setHosts records the canonical hosts of entries CanonicalHost accepts, once
// each in file order, a port dropped: the ops policy admits only them, and
// the authority list is built over their aliases.
func (s *server) setHosts(entries []string) {
	s.allowed = nil
	for _, e := range entries {
		if h := httpserver.CanonicalHost(strings.TrimSpace(e)); h != "" && !slices.Contains(s.allowed, h) {
			s.allowed = append(s.allowed, h)
		}
	}
	s.ops, _ = httpserver.ParseHostSetting(wirecodes.AllowedHostsSetting, s.allowed, hostResponder())
	s.setAuthorities(s.allowed)
}

// setAuthorities builds the authority list over an alias for each of hosts.
func (s *server) setAuthorities(hosts []string) {
	s.aliases = make([]string, len(hosts))
	for i, h := range hosts {
		s.aliases[i] = hostAlias(h)
	}
	s.authorities, s.refusals = httpserver.NewAuthorities(nil, s.aliases)
}

// hostAlias is the https origin of a CanonicalHost value, an IPv6 address in
// brackets, and "" for "", a blank entry NewAuthorities skips.
func hostAlias(host string) string {
	if host == "" {
		return ""
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
		return "https://[" + host + "]"
	}
	return "https://" + host
}

// aliasRefused reports whether httpserver.NewAuthorities refuses host's
// alias, which it does for a name CanonicalHost admits outside the LDH
// grammar, such as one holding an underscore.
func aliasRefused(host string) bool {
	_, refused := httpserver.NewAuthorities(nil, []string{hostAlias(host)})
	return len(refused.Aliases) > 0
}

func hostResponder() httpserver.HostAllowlistOption {
	return httpserver.WithHostResponder(wirecodes.Catalog.Responder())
}

// admitting is s with configured, the auth section's passkey and OIDC
// callback hosts, also in its authority list.
func (s Server) admitting(configured []string) Server {
	if s.p == nil || len(configured) == 0 {
		return s
	}
	c := *s.p
	hosts := append(slices.Clone(c.allowed), configured...)
	c.setAuthorities(hosts)
	return Server{&c}
}

// rootFailedServer is a root-level failure's fail-closed value: default log
// fields, no trusted proxy, an empty authority list, which admits only IP
// literals and localhost on the product ports, and no Host on the ops
// listener (access rule 12.1).
func rootFailedServer() Server {
	s := &server{level: slog.LevelInfo, format: formatJSON}
	s.setHosts(nil)
	return Server{s}
}

// failClosedServer is a failed server section's value, read from its nodes as
// written (two when the key is repeated): no trusted proxy, each log field its
// own value when valid, else its default, and host policies of the valid
// entries as written. A list it cannot read, an alias or a merge key gives
// rootFailedServer's policies. A null is formschema.IsNull's, a tag rule, so
// a written !!str ~ is a string, an unreadable list.
func failClosedServer(nodes []*yaml.Node) Server {
	if len(nodes) != 1 {
		return rootFailedServer()
	}
	n := nodes[0]
	s := &server{level: slog.LevelInfo, format: formatJSON}
	if formschema.IsNull(n) {
		s.setHosts(nil)
		return Server{s}
	}
	if n.Kind != yaml.MappingNode {
		return rootFailedServer()
	}
	fields := map[string][]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode || k.ShortTag() == tagMerge {
			return rootFailedServer()
		}
		fields[k.Value] = append(fields[k.Value], n.Content[i+1])
	}
	if v, ok := enumText(fields[keyLogLevel]); ok {
		if l, ok := logLevels[v]; ok {
			s.level = l
		}
	}
	if v, ok := enumText(fields[keyLogFormat]); ok && (v == formatJSON || v == formatText) {
		s.format = v
	}
	s.setHosts(writtenHosts(fields[keyAllowedHosts]))
	return Server{s}
}

// enumText is a field's text when it is set once to a scalar.
func enumText(nodes []*yaml.Node) (string, bool) {
	if len(nodes) != 1 || nodes[0].Kind != yaml.ScalarNode {
		return "", false
	}
	return nodes[0].Value, true
}

// writtenHosts is the scalar elements of allowed_hosts as written, none when
// the list is repeated or not a list.
func writtenHosts(nodes []*yaml.Node) []string {
	if len(nodes) != 1 || nodes[0].Kind != yaml.SequenceNode {
		return nil
	}
	var entries []string
	for _, e := range nodes[0].Content {
		if e.Kind == yaml.ScalarNode && !formschema.IsNull(e) {
			entries = append(entries, e.Value)
		}
	}
	return entries
}
