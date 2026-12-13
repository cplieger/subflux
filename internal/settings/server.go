package settings

import (
	"context"
	"log/slog"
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

// rootEntry is the host-list entry a root-level failure passes to
// httpserver.ParseHostList: non-blank so the policy engages, and refused by
// CanonicalHost so it admits no Host.
const rootEntry = "(root)"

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
		Help: "Host names the web interface answers to; empty answers IP addresses, localhost and the hosts of the passkey origins and the OIDC redirect URL.",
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

// Server is the server section; its zero value trusts no proxy, has no host
// policy, so admits every Host, and logs at INFO in JSON.
type Server struct{ p *server }

type server struct {
	hosts   *httpserver.HostPolicy
	ops     *httpserver.HostPolicy
	format  string
	proxies []string
	allowed []string
	level   slog.Level
	// unlisted is an allowed_hosts holding no entry, so hosts also admits
	// IP literals, localhost and the hosts admitting adds.
	unlisted bool
	exempt   bool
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

// Hosts is the product listener's httpserver.ParseHostList policy over
// allowed_hosts, always active. A list with no entry admits IP literals,
// localhost and the passkey and OIDC callback hosts of the auth section in
// force. A valid section's policy takes WithLoopbackExempt(true), so a
// loopback peer naming a loopback Host is admitted. A failed file's policy
// never exempts loopback; failClosedServer and denyAllServer own which Hosts
// it admits. The zero Server's is nil, which admits every Host.
func (s Server) Hosts() *httpserver.HostPolicy {
	if s.p == nil {
		return nil
	}
	return s.p.hosts
}

// OpsHosts is the ops listener's policy over the same entries as Hosts, with
// no IP literal, localhost or loopback widening: a list with no entry admits
// no Host, and httpserver.ListenOps passes a request LoopbackRequest holds
// whatever it answers. The zero Server's is nil, which ListenOps reads as
// refusing every Host.
func (s Server) OpsHosts() *httpserver.HostPolicy {
	if s.p == nil {
		return nil
	}
	return s.p.ops
}

// AllowedHosts is the canonical hosts of the allowed_hosts entries
// ParseHostList accepted, once each in file order, nil for none.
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
// level and log format; Hosts and OpsHosts follow from AllowedHosts, how the
// section parsed, which Snapshot.Server's ok tells, and for an unlisted
// section the auth section's hosts.
func (s Server) Equal(o Server) bool {
	return slices.Equal(s.TrustedProxies(), o.TrustedProxies()) && slices.Equal(s.AllowedHosts(), o.AllowedHosts()) &&
		s.LogLevel() == o.LogLevel() && s.LogFormat() == o.LogFormat()
}

// parseServer reads the server section, nil when absent. Each blank
// trusted_proxies entry, which httpserver skips, and each allowed_hosts entry
// CanonicalHost refuses is a field error at its index, so a Server never runs
// a partial host list.
func parseServer(n *yaml.Node) (Server, []formschema.FieldError) {
	vals, errs := serverSchema.Decode(n)
	s := &server{proxies: vals.StringList(keyTrustedProxies)}
	for i, e := range s.proxies {
		if strings.TrimSpace(e) == "" {
			errs = append(errs, formschema.FieldError{Path: index(keyTrustedProxies, i), Code: errcode.FieldMalformed, Message: proxyMessage})
		}
	}
	hosts := vals.StringList(keyAllowedHosts)
	for i, e := range hosts {
		if httpserver.CanonicalHost(strings.TrimSpace(e)) == "" {
			errs = append(errs, formschema.FieldError{Path: index(keyAllowedHosts, i), Code: errcode.FieldMalformed, Message: "must be a host name or address, with an optional port, such as nas.lan or nas.lan:8374"})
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
	s.setHosts(hosts, true)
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

// setHosts builds s's product and ops policies over entries, each refused
// Host answered through the catalog, and records the canonical hosts they
// accepted, once each in file order: the keys the policies match, a port
// dropped. exempt is the product policy's WithLoopbackExempt.
func (s *server) setHosts(entries []string, exempt bool) {
	s.unlisted, s.exempt = len(entries) == 0, exempt
	s.allowed = nil
	for _, e := range entries {
		if h := httpserver.CanonicalHost(strings.TrimSpace(e)); h != "" && !slices.Contains(s.allowed, h) {
			s.allowed = append(s.allowed, h)
		}
	}
	s.ops, _ = httpserver.ParseHostList(entries, hostResponder())
	s.hosts = s.productPolicy(entries, nil)
}

// productPolicy is the product listener's policy over entries; with none it
// admits IP literals, localhost and configured instead, the hosts the
// settings name subflux by.
func (s *server) productPolicy(entries, configured []string) *httpserver.HostPolicy {
	opts := []httpserver.HostAllowlistOption{hostResponder(), httpserver.WithLoopbackExempt(s.exempt)}
	if s.unlisted {
		entries = append([]string{"localhost"}, configured...)
		opts = append(opts, httpserver.WithIPLiteralHosts(true))
	}
	p, _ := httpserver.ParseHostList(entries, opts...)
	return p
}

func hostResponder() httpserver.HostAllowlistOption {
	return httpserver.WithHostResponder(wirecodes.Catalog.Responder())
}

// admitting is s with configured, the auth section's passkey and OIDC
// callback hosts, admitted when allowed_hosts holds no entry; a listed
// section is returned as it is, since CheckHosts holds those hosts to it.
func (s Server) admitting(configured []string) Server {
	if s.p == nil || !s.p.unlisted || len(configured) == 0 {
		return s
	}
	c := *s.p
	c.hosts = c.productPolicy(nil, configured)
	return Server{&c}
}

// denyAllServer is a root-level failure's fail-closed value: default log
// fields, no trusted proxy, every Host refused.
func denyAllServer() Server {
	s := &server{level: slog.LevelInfo, format: formatJSON}
	s.setHosts([]string{rootEntry}, false)
	return Server{s}
}

// failClosedServer is a failed server section's value, read from its nodes as
// written (two when the key is repeated): no trusted proxy, each log field its
// own value when valid, else its default, and host policies of the entries as
// written. Each refused element passes its path text, which CanonicalHost
// refuses, so a list with no valid entry denies every Host, as does a list it
// cannot read, an alias or a merge key; no list or a null section admits what
// an empty list does. A null is formschema.IsNull's, a tag rule, so a written
// !!str ~ is a string, an unreadable list.
func failClosedServer(nodes []*yaml.Node) Server {
	if len(nodes) != 1 {
		return denyAllServer()
	}
	n := nodes[0]
	s := &server{level: slog.LevelInfo, format: formatJSON}
	if formschema.IsNull(n) {
		s.setHosts(nil, false)
		return Server{s}
	}
	if n.Kind != yaml.MappingNode {
		return denyAllServer()
	}
	fields := map[string][]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode || k.ShortTag() == tagMerge {
			return denyAllServer()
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
	entries, ok := writtenHosts(fields[keyAllowedHosts])
	if !ok {
		entries = []string{rootEntry}
	}
	s.setHosts(entries, false)
	return Server{s}
}

// enumText is a field's text when it is set once to a scalar.
func enumText(nodes []*yaml.Node) (string, bool) {
	if len(nodes) != 1 || nodes[0].Kind != yaml.ScalarNode {
		return "", false
	}
	return nodes[0].Value, true
}

// writtenHosts is allowed_hosts as written, each element that is not a
// non-blank scalar replaced by its path text; false when the list is repeated
// or not a list.
func writtenHosts(nodes []*yaml.Node) ([]string, bool) {
	switch {
	case len(nodes) == 0:
		return nil, true
	case len(nodes) > 1:
		return nil, false
	}
	n := nodes[0]
	if formschema.IsNull(n) {
		return nil, true
	}
	if n.Kind != yaml.SequenceNode {
		return nil, false
	}
	entries := make([]string, 0, len(n.Content))
	for i, e := range n.Content {
		text := strings.TrimSpace(e.Value)
		if e.Kind != yaml.ScalarNode || formschema.IsNull(e) || text == "" {
			text = index("server."+keyAllowedHosts, i)
		}
		entries = append(entries, text)
	}
	return entries, true
}
