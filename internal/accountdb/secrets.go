package accountdb

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"

	"github.com/cplieger/bolttable"
)

// AuthSecrets are the two keys account.Config needs: the failure-record
// HMAC key and the device-cookie key.
type AuthSecrets struct{ FailureKey, DeviceKey [32]byte }

// AuthSecrets reads the keys, creating them from crypto/rand on the first
// call, inside one Update: a rerun or two concurrent first calls store one
// value and both return it. They live in auth, so a core reset keeps them.
func (s *Store) AuthSecrets(ctx context.Context) (AuthSecrets, error) {
	var out AuthSecrets
	err := s.write(ctx, "auth secrets", s.db.update, func(tx *bolttable.Tx) error {
		row, ok, err := s.a.secrets.get(tx.Read(), constKey{})
		if err != nil {
			return err
		}
		if !ok {
			// rand.Read never fails: https://pkg.go.dev/crypto/rand#Read (Go 1.24).
			_, _ = rand.Read(row.FailureKey[:])
			_, _ = rand.Read(row.DeviceKey[:])
			if err := s.a.secrets.put(tx, constKey{}, &row); err != nil {
				return err
			}
		}
		out = AuthSecrets{FailureKey: row.FailureKey, DeviceKey: row.DeviceKey}
		return nil
	})
	if err != nil {
		return AuthSecrets{}, err
	}
	return out, nil
}

// FingerprintKey is the HMAC key of the source fingerprints ReconcileScope
// compares (mediasource.EntryFingerprints), derived from the failure-record
// key with HKDF-SHA-256 under its own label (RFC 5869 section 3.2), so it
// lives in auth and survives a core reset without changing auth's format.
func (s *Store) FingerprintKey(ctx context.Context) ([]byte, error) {
	sec, err := s.AuthSecrets(ctx)
	if err != nil {
		return nil, err
	}
	return hkdf.Key(sha256.New, sec.FailureKey[:], nil, "subflux source fingerprints", sha256.Size)
}
