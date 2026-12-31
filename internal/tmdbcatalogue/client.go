// Package tmdbcatalogue is TMDB's reader of a series for seriesorder: its
// key order from the series' seasons and every other order from its episode
// groups. A request reaches only https://api.themoviedb.org, dialed on a
// public address or named to the proxy New is given, and carries the user's
// API read access token as its bearer, never in the URL.
package tmdbcatalogue

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

const (
	host        = "api.themoviedb.org"
	origin      = "https://" + host
	maxAttempts = 3
)

// transportOptions extend the ssrf transport New builds; tests add a resolver.
var transportOptions []ssrf.TransportOption

var errAbsent = errtext.New("HTTP 404")

// client reads TMDB's API; it is safe for concurrent use.
type client struct {
	http *http.Client
	log  *slog.Logger
	auth string
}

func newClient(base *http.Client, proxy func(*http.Request) (*url.URL, error), token string, log *slog.Logger) *client {
	c := &http.Client{}
	if base != nil {
		*c = *base
	}
	c.Transport = ssrf.SafeTransport(append(slices.Clone(transportOptions),
		ssrf.WithProxy(proxy), ssrf.WithFixedHosts(host), ssrf.WithLogger(log))...)
	c.CheckRedirect = httpclient.RedirectPolicy(httpclient.WithSameOrigin(true))
	return &client{http: c, log: log, auth: "Bearer " + token}
}

// get reads origin+path?query in at most 3 attempts inside ctx's deadline.
// A 404 is errAbsent; a 401 wraps mediasource.ErrCatalogueRefused; a 408,
// 429, 5xx or transport failure, after the last attempt, is
// httpclient.IsTransient.
func (c *client) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	u := origin + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return httpclient.Do(ctx, func(ctx context.Context) ([]byte, error) {
		b, err := c.attempt(ctx, u)
		if err != nil {
			return nil, errtext.Errorf("%w", err)
		}
		return b, nil
	},
		httpclient.WithMaxAttempts(maxAttempts), httpclient.WithLogger(c.log), httpclient.WithLabel("tmdb"),
		httpclient.WithExhaustedLevel(slog.LevelDebug))
}

func (c *client) attempt(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", buildinfo.UserAgent())
	req.Header.Set("Authorization", c.auth)
	resp, err := c.http.Do(req) // #nosec G704 -- u is the constant origin plus a path of checked ids
	if err != nil {
		return nil, httpclient.LogSafeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return httpclient.ReadLimitedBody(resp.Body, maxBody)
	}
	httpclient.Drain(resp.Body)
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, errAbsent
	case http.StatusUnauthorized:
		return nil, refusedError{}
	}
	return nil, &statusError{code: resp.StatusCode, retryAfter: httpclient.ParseRetryAfter(resp.Header.Get("Retry-After"))}
}

// refusedError is TMDB's 401, which it answers for a token it does not
// accept (https://developer.themoviedb.org/docs/errors, codes 3, 7 and 10).
type refusedError struct{}

func (refusedError) Error() string      { return refusedError{}.Said().String() }
func (refusedError) Said() errtext.Said { return errtext.Say("HTTP 401") }
func (refusedError) Unwrap() error      { return mediasource.ErrCatalogueRefused }

// statusError is an answer other than 200, 401 or 404; httpclient.Do
// retries one httpclient.IsRetryableStatus holds for, after its capped
// Retry-After when it sent one.
type statusError struct {
	code       int
	retryAfter time.Duration
}

func (e *statusError) Error() string      { return e.Said().String() }
func (e *statusError) Said() errtext.Said { return errtext.Say("HTTP %d", e.code) }

func (e *statusError) IsTransient() bool             { return httpclient.IsRetryableStatus(e.code) }
func (e *statusError) RetryAfterHint() time.Duration { return e.retryAfter }

// seriesError names the series alone: the source chose the order and the
// language.
func seriesError(id uint64, err error) error {
	return errtext.Errorf("TMDB could not read series %d: %w", id, err)
}

func seriesPath(id uint64) string { return "/3/tv/" + strconv.FormatUint(id, 10) }

func absent(err error) bool { return errors.Is(err, errAbsent) }
