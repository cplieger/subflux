package statedb

import (
	"slices"

	"github.com/cplieger/bolttable"
)

// accountTx is the account.Tx one Update callback receives, valid only
// until that callback returns.
type accountTx struct {
	s     *Store
	tx    *bolttable.Tx
	edits *callerEdits
}

func (x *accountTx) read() authReader { return authReader{a: x.s.a, r: x.tx.Read()} }

// callerEdits records each value a call's runs assign into its caller's
// records. db.Batch may rerun a call after rolling a run back, so each run
// first restores what the previous run assigned, and a failed call restores
// all of it: the caller keeps only the committed run's IDs and lineage.
type callerEdits struct{ restore []func() }

// set assigns v to *dst for the caller, undone if this run does not commit.
func set[T any](x *accountTx, dst *T, v T) {
	old := *dst
	x.edits.restore = append(x.edits.restore, func() { *dst = old })
	*dst = v
}

func (e *callerEdits) revert() {
	for _, undo := range slices.Backward(e.restore) {
		undo()
	}
	e.restore = e.restore[:0]
}

// authReader reads auth's rows as access records, each a fresh decoded
// value the caller owns (rule 2).
type authReader struct {
	a *authTables
	r *bolttable.ReadTx
}

// authTable, authIndex and authCounter are auth's bolttable tables with
// storeError over every error they return: an account.Tx method hands its
// error to the Update callback before the write funnel words it.
type authTable[K, V any] struct{ t *bolttable.Table[K, V] }

func (w authTable[K, V]) Get(r *bolttable.ReadTx, k K) (v V, found bool, err error) {
	v, found, err = w.t.Get(r, k)
	return v, found, storeError(err)
}

func (w authTable[K, V]) Scan(r *bolttable.ReadTx, rg bolttable.Range, fn func(K, *V) (bool, error)) error { //nolint:gocritic // hugeParam: bolttable's Scan takes a Range by value
	return storeError(w.t.Scan(r, rg, fn))
}

func (w authTable[K, V]) Put(tx *bolttable.Tx, k K, v *V) error {
	return storeError(w.t.Put(tx, k, v))
}

func (w authTable[K, V]) Delete(tx *bolttable.Tx, k K) (bool, error) {
	found, err := w.t.Delete(tx, k)
	return found, storeError(err)
}

func (w authTable[K, V]) NextID(tx *bolttable.Tx) (uint64, error) {
	n, err := w.t.NextID(tx)
	return n, storeError(err)
}

type authIndex[K, V any] struct{ ix *bolttable.Index[K, V] }

func (w authIndex[K, V]) Lookup(r *bolttable.ReadTx, key []byte) (k K, proj []byte, found bool, err error) {
	k, proj, found, err = w.ix.Lookup(r, key)
	return k, proj, found, storeError(err)
}

func (w authIndex[K, V]) Scan(r *bolttable.ReadTx, rg bolttable.Range, fn func(ikey []byte, k K, proj []byte) (bool, error)) error { //nolint:gocritic // hugeParam: bolttable's Scan takes a Range by value
	return storeError(w.ix.Scan(r, rg, fn))
}

type authCounter[K, V any] struct{ c *bolttable.Counter[K, V] }

func (w authCounter[K, V]) Value(r *bolttable.ReadTx) (int64, error) {
	n, err := w.c.Value(r)
	return n, storeError(err)
}
