package app

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/cplieger/go/envx/v3"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// proxyFunc picks the proxy for an outbound request; a nil URL dials direct.
type proxyFunc = func(*http.Request) (*url.URL, error)

// proxyKeys are the variables envx.Proxy reads, named in the start log.
var proxyKeys = [...]string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY"}

// outboundProxy reads the outbound proxy settings once and logs which keys
// are set, never a value. A refusal names the key and envx.Proxy's fixed
// reason, never the value.
func outboundProxy() (proxyFunc, error) {
	proxy, err := envx.Proxy(dialableProxy)
	if err != nil {
		return nil, errtext.Errorf("could not use the outbound proxy settings: %s", errtext.Own(err.Error()))
	}
	set := make([]string, 0, len(proxyKeys))
	for _, k := range proxyKeys {
		if os.Getenv(k) != "" {
			set = append(set, k)
		}
	}
	slog.Info("outbound proxy settings", "set", strings.Join(set, ", "))
	return proxy, nil
}

// dialableProxy is httpclient.ProxyFunc that also refuses a proxy URL ssrf's
// dial would refuse, socks5h among them, so a setting that starts works for
// every client and not only the httpclient ones.
func dialableProxy(httpProxy, httpsProxy, noProxy string) (proxyFunc, error) {
	proxy, err := httpclient.ProxyFunc(httpProxy, httpsProxy, noProxy)
	if err != nil {
		return nil, err
	}
	for _, v := range [...]string{httpProxy, httpsProxy} {
		if v == "" {
			continue
		}
		// ProxyFunc has refused a value that does not parse; CheckProxyURL
		// refuses a nil URL anyway.
		u, _ := url.Parse(v)
		if pe, ok := errors.AsType[*ssrf.ProxyError](ssrf.CheckProxyURL(u)); ok {
			return nil, ssrfProxyError{reason: pe.Reason}
		}
	}
	return proxy, nil
}

// ssrfProxyError is a proxy URL ssrf refuses. Its text is the reason's fixed
// label alone, which envx.Proxy shows through ProxyReason: ssrf's own error
// text carries the proxy's host and port.
type ssrfProxyError struct{ reason ssrf.ProxyReason }

func (e ssrfProxyError) Error() string { return e.reason.String() }

// ProxyReason is the label envx.Proxy copies into its refusal.
func (e ssrfProxyError) ProxyReason() string { return e.reason.String() }
