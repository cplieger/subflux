package app

import (
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/cplieger/go/core/envx"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// proxyFunc picks the proxy for an outbound request; a nil URL dials direct.
type proxyFunc = func(*http.Request) (*url.URL, error)

// proxyKeys are the variables envx.Proxy reads, named in the start log.
var proxyKeys = [...]string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY"}

// outboundProxy reads the outbound proxy settings once and logs which keys
// are set, never a value; a refusal names the key, never the value.
func outboundProxy() (proxyFunc, error) {
	proxy, err := envx.Proxy(dialableProxy)
	if err != nil {
		// envx.Proxy builds its refusal from key names and fixed text and never
		// reads dialableProxy's error, which can hold parts of the value.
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

// dialableProxy is httpclient.ProxyFunc that also refuses the proxy URLs
// ssrf's dial refuses (socks5h, a zoned IPv6 host), so a setting is checked
// at start for both transports. Its errors can name parts of the setting.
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
		if err := ssrf.CheckProxyURL(u); err != nil {
			return nil, err
		}
	}
	return proxy, nil
}
