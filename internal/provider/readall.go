package provider

import (
	"context"
	"errors"
	"net/http"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// ReadAll reads resp's body and closes it. A body past limit (at most
// MaxBody) fails as Permanent with CauseTooLarge and is never truncated; a
// read error is Transient with its cause.
func ReadAll(resp *http.Response, limit int64) ([]byte, error) {
	limit = min(limit, MaxBody)
	ctx, host := context.Background(), ""
	if resp.Request != nil {
		ctx, host = resp.Request.Context(), resp.Request.URL.Hostname()
	}
	b, err := httpclient.ReadLimitedBody(resp.Body, limit)
	switch _, tooLarge := errors.AsType[*httpclient.ResponseTooLargeError](err); {
	case tooLarge:
		return nil, &Failure{Kind: Permanent, Cause: httpclient.CauseTooLarge, Host: host, Msg: errtext.Say("body over its %d-byte limit", limit)}
	case err != nil:
		return nil, transportFailure(ctx, host, err)
	}
	return b, nil
}
