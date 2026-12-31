package app

import (
	"log/slog"
	"net/netip"
	"slices"
	"sync/atomic"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/wirecodes"
)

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
	h.put(r.Hosts())
	return h
}

// apply makes r's names the live ones; the certificate is issued anew for them.
func (h *hostList) apply(r *accounts.Reach) error {
	hosts := r.Hosts()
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
		slog.Warn("tls.certificate.unwritten", "detail", "the serving certificate could not be written to its file; the new certificate is served", "error", errtext.Line(err), "", errtext.Detail(err))
	}
	h.put(hosts)
	return nil
}

func (h *hostList) put(hosts []string) {
	policy, _ := httpserver.ParseHostSetting(wirecodes.AllowedHostsSetting, hosts, httpserver.WithDirectHosts(true))
	h.hosts = hosts
	h.ops.Store(policy)
}
