package skyhook

import (
	"log/slog"
	"net/http"
)

// NewOver is New's client with rt in place of the network, for the
// external tests that run seriesorder over a fake SkyHook.
func NewOver(rt http.RoundTripper) *Client {
	c := New(nil, nil, slog.New(slog.DiscardHandler))
	c.http.Transport = rt
	return c
}
