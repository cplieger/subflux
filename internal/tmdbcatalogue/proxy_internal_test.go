package tmdbcatalogue

import (
	"log/slog"
	"net/http"
	"net/url"
	"testing"

	"github.com/cplieger/subflux/internal/proxytest"
)

func TestTransportChecksAnUnlistedHostBeforeASOCKSProxy(t *testing.T) {
	proxytest.WantAddressCheckedBeforeSOCKS(t, func(proxy func(*http.Request) (*url.URL, error)) http.RoundTripper {
		return newClient(nil, proxy, token, slog.New(slog.DiscardHandler)).http.Transport
	})
}
