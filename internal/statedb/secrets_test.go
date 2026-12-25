package statedb

import (
	"bytes"
	"sync"
	"testing"
)

func TestAuthSecretsCreatedOnce(t *testing.T) {
	t.Parallel()
	path := tempPath(t)
	s := mustOpen(t, path, productionConfig())
	var (
		wg   sync.WaitGroup
		got  [8]AuthSecrets
		errs [8]error
	)
	for i := range got {
		wg.Go(func() { got[i], errs[i] = s.AuthSecrets(t.Context()) })
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
		if got[i] != got[0] {
			t.Errorf("call %d returned other keys than call 0", i)
		}
	}
	if got[0].FailureKey == ([32]byte{}) || got[0].DeviceKey == ([32]byte{}) || got[0].FailureKey == got[0].DeviceKey {
		t.Error("want two distinct random keys")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := mustOpen(t, path, productionConfig()).AuthSecrets(t.Context())
	if err != nil || again != got[0] {
		t.Errorf("after a reopen: %v, keys equal %v; want the stored keys", err, again == got[0])
	}
}

// TestFingerprintKeyStable: the key survives a reopen, or every boot would
// see every source edited, and is none of the stored keys.
func TestFingerprintKeyStable(t *testing.T) {
	t.Parallel()
	path := tempPath(t)
	s := mustOpen(t, path, productionConfig())
	key, err := s.FingerprintKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sec, err := s.AuthSecrets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 || bytes.Equal(key, sec.FailureKey[:]) || bytes.Equal(key, sec.DeviceKey[:]) {
		t.Errorf("key %x: want 32 bytes apart from the stored keys", key)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := mustOpen(t, path, productionConfig()).FingerprintKey(t.Context())
	if err != nil || !bytes.Equal(again, key) {
		t.Errorf("after a reopen: %x, %v; want %x", again, err, key)
	}
}
