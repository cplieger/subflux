package statedb

import (
	"context"
	"math"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// ReserveOrdinal returns the next ordinal of k's numbered files: above
// highestOnDisk and above every ordinal it returned before for k, so none is
// ever reused while k's instance lives. It refuses a negative highestOnDisk,
// an unknown instance, and an ordinal past math.MaxInt, storing nothing; once
// math.MaxInt is returned every later call for k is refused, across restarts.
func (s *Store) ReserveOrdinal(ctx context.Context, k OrdinalKey, highestOnDisk int) (int, error) {
	if highestOnDisk < 0 {
		return 0, errtext.Errorf("the highest file number on disk, %d, is negative", highestOnDisk)
	}
	var n uint64
	err := s.write(ctx, "reserve ordinal", s.db.update, func(tx *bolttable.Tx) error {
		r := tx.Read()
		_, known, err := s.t.instances.Get(r, k.Inst)
		if err != nil {
			return err
		}
		if !known {
			return errtext.Errorf("the file number names instance %d, which is unknown", k.Inst)
		}
		row, _, err := s.t.ordinals.Get(r, k)
		if err != nil {
			return err
		}
		n = max(row.Next, uint64(highestOnDisk)+1) //nolint:gosec // G115: highestOnDisk >= 0, checked above
		if n > math.MaxInt {
			return errOrdinalsExhausted
		}
		return s.t.ordinals.Put(tx, k, &ordinalRow{Next: n + 1})
	})
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

var errOrdinalsExhausted = errtext.New("no file number is left for this language's numbered subtitles")
