package statedb

import (
	"context"
	"errors"
	"syscall"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// storeError is err with storeWords, so errtext.Line names a bolttable fact
// however subflux wraps it; every bolttable error passes through it before
// statedb returns or renders it, since bolttable is importable here only.
func storeError(err error) error { return errtext.Wrap(err, storeWords) }

// storeWords is the words for the first bolttable sentinel err matches,
// then the errno its chain holds if any.
func storeWords(err error) (string, bool) {
	for _, n := range sentinelWords {
		if !errors.Is(err, n.err) {
			continue
		}
		if e, ok := errors.AsType[syscall.Errno](err); ok {
			return n.words + ": " + e.Error(), true
		}
		return n.words, true
	}
	return "", false
}

// errCorrupt is ErrCorrupt with storeWords, the operand of statedb's own
// corrupt-store errors.
var errCorrupt = storeError(ErrCorrupt)

var sentinelWords = []struct {
	err   error
	words string
}{
	{bolttable.ErrCommit, "the store write did not commit"},
	{bolttable.ErrCorrupt, "a stored row does not decode"},
	{bolttable.ErrFormat, "the stored format differs from the schema"},
	{bolttable.ErrConflict, "a unique index conflict"},
	{bolttable.ErrLocked, "the store file is locked"},
	{bolttable.ErrInvalidFile, "the store file is not a valid database"},
	{bolttable.ErrNewerBuild, "the store file was written by a newer build"},
	{bolttable.ErrReset, "the store reset failed"},
	{bolttable.ErrPublished, "the backup was published, not made durable"},
	{bolttable.ErrClosed, "the store is closed"},
}

// view is s.db.View with storeError over its error.
func (s *Store) view(ctx context.Context, fn func(*bolttable.ReadTx) error) error {
	return storeError(s.db.View(ctx, fn))
}
