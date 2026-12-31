package app

import (
	"context"
	"log/slog"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/statedb"
)

// keyStore keeps the keys that a server refused three times, as hashes.
type keyStore struct {
	*statedb.Store
	h *accounts.Hasher
}

func (s *keyStore) Hash(ctx context.Context, key masked.Secret) (string, error) {
	return s.h.Hash(ctx, key.Reveal())
}

func (s *keyStore) Verify(ctx context.Context, fingerprint string, key masked.Secret) (bool, error) {
	return s.h.Verify(ctx, fingerprint, key.Reveal())
}

// sendAgain lets the key of a server that somebody has saved be sent again.
func sendAgain(ctx context.Context, keys *keygate.Gates, kind, id string, key masked.Secret) {
	if err := keys.Forget(ctx, kind, id, key); err != nil && ctx.Err() == nil {
		slog.Warn("connection.key.kept_back", "detail", "the saved key was refused before and could not be let through again; test the connection", "kind", kind, "id", id, "error", errtext.Line(err), "", errtext.Detail(err))
	}
}
