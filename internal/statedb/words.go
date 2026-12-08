package statedb

import (
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// bolttable's sentinels in subflux's words, so a store failure wrapped
// anywhere in subflux keeps what went wrong in errtext.Line; bolttable is
// importable here only.
func init() {
	for _, n := range []struct {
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
	} {
		errtext.Name(n.words, n.err)
	}
}
