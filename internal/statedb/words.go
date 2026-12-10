package statedb

import (
	"context"
	"errors"
	"syscall"

	"github.com/cplieger/access/account"
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// storeError is err with storeWords. A bolttable error statedb returns or
// renders without it shows as a Go type in errtext.Line: storeDB holds that
// for every DB method, and TestStoreErrorsInOwnWords pins the Open error and
// the table errors conflictErr and placed render inside a transaction.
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
// corrupt-store errors; TestNoBareStoreSentinelOperand holds them to it.
var errCorrupt = storeError(ErrCorrupt)

// The account sentinels conflictErr answers, with words: errtext.Line
// cannot read access's sentinels.
var (
	errUsernameTaken       = errtext.Wrap(account.ErrUsernameTaken, fixedWords(errtext.Say("the username is taken")))
	errOIDCIdentityTaken   = errtext.Wrap(account.ErrOIDCIdentityTaken, fixedWords(errtext.Say("the identity provider account is already linked")))
	errDuplicateCredential = errtext.Wrap(account.ErrDuplicateCredential, fixedWords(errtext.Say("the passkey is already registered")))
)

func fixedWords(said errtext.Said) func(error) (errtext.Said, bool) {
	return func(error) (errtext.Said, bool) { return said, true }
}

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

// storeDB is the store's bolttable.DB with storeError over the error of
// every method that returns one.
type storeDB struct{ db *bolttable.DB }

func (d storeDB) view(ctx context.Context, fn func(*bolttable.ReadTx) error) error {
	return storeError(d.db.View(ctx, fn))
}

func (d storeDB) update(ctx context.Context, fn func(*bolttable.Tx) error) error {
	return storeError(d.db.Update(ctx, fn))
}

func (d storeDB) batch(ctx context.Context, fn func(*bolttable.Tx) error) error {
	return storeError(d.db.Batch(ctx, fn))
}

func (d storeDB) backup(ctx context.Context, path string) error {
	return storeError(d.db.Backup(ctx, path))
}

func (d storeDB) stats(ctx context.Context) (bolttable.Stats, error) {
	st, err := d.db.Stats(ctx)
	return st, storeError(err)
}

func (d storeDB) verify(ctx context.Context, repair bool) (bolttable.VerifyReport, error) {
	rep, err := d.db.Verify(ctx, repair)
	return rep, storeError(err)
}

func (d storeDB) close() error { return storeError(d.db.Close()) }

func (d storeDB) epoch() [16]byte { return d.db.Epoch() }
