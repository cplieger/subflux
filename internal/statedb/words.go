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
func storeWords(err error) (errtext.Said, bool) {
	for _, n := range sentinelWords {
		if !errors.Is(err, n.err) {
			continue
		}
		if e, ok := errors.AsType[syscall.Errno](err); ok {
			return errtext.Say("%s: %s", n.words, errtext.Own(e.Error())), true
		}
		return n.words, true
	}
	return errtext.Said{}, false
}

// errCorrupt is ErrCorrupt with storeWords, the operand of statedb's own
// corrupt-store errors.
var errCorrupt = storeError(ErrCorrupt)

var sentinelWords = []struct {
	err   error
	words errtext.Said
}{
	{bolttable.ErrCommit, errtext.Say("the store write did not commit")},
	{bolttable.ErrCorrupt, errtext.Say("a stored row does not decode")},
	{bolttable.ErrFormat, errtext.Say("the stored format differs from the schema")},
	{bolttable.ErrConflict, errtext.Say("a unique index conflict")},
	{bolttable.ErrLocked, errtext.Say("the store file is locked")},
	{bolttable.ErrInvalidFile, errtext.Say("the store file is not a valid database")},
	{bolttable.ErrNewerBuild, errtext.Say("the store file was written by a newer build")},
	{bolttable.ErrReset, errtext.Say("the store reset failed")},
	{bolttable.ErrPublished, errtext.Say("the backup was published, not made durable")},
	{bolttable.ErrClosed, errtext.Say("the store is closed")},
}

func (s *Store) view(ctx context.Context, fn func(*bolttable.ReadTx) error) error {
	return storeError(s.db.View(ctx, fn))
}
