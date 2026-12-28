package app

import (
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// hostsOf are the names subflux answers for beside its bare address, the one
// of its address among them.
func hostsOf(r *accounts.Reach) []string {
	var out []string
	for _, n := range append(slices.Clone(r.Names), strings.TrimPrefix(r.Address, "https://")) {
		if h := httpserver.CanonicalHost(n); h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// origins are hosts as the list of the product ports takes them.
func origins(hosts []string) []string {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		if ip, err := netip.ParseAddr(h); err == nil && ip.Is6() {
			h = "[" + h + "]"
		}
		out[i] = "https://" + h
	}
	return out
}

// hostList is the names the product ports and the ops port answer for, all of
// which the settings have checked. The enforcer is its only writer.
type hostList struct {
	certs *httpserver.Certs
	ops   atomic.Pointer[httpserver.HostPolicy]
	hosts []string
}

// newHostList is the list certs was opened with.
func newHostList(certs *httpserver.Certs, r *accounts.Reach) *hostList {
	h := &hostList{certs: certs}
	h.put(hostsOf(r))
	return h
}

// apply makes r's names the live ones; the certificate is issued anew for them.
func (h *hostList) apply(r *accounts.Reach) error {
	hosts := hostsOf(r)
	if slices.Equal(hosts, h.hosts) {
		return nil
	}
	list, _ := httpserver.NewAuthorities(nil, origins(hosts))
	live := false
	err := h.certs.Save(list, func() error { live = true; return nil })
	if err != nil && !live {
		return err
	}
	if err != nil {
		slog.Warn("the serving certificate could not be written to its file; the new certificate is served", "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
	h.put(hosts)
	return nil
}

func (h *hostList) put(hosts []string) {
	policy, _ := httpserver.ParseHostSetting(wirecodes.AllowedHostsSetting, hosts)
	h.hosts = hosts
	h.ops.Store(policy)
}
