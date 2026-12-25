package statedb

import "github.com/cplieger/go/httpwire"

// Owner maps every sentinel the store's reads and SetLock return to the code
// the API answers for it.
var Owner = &httpwire.Owner{
	Name: "statedb",
	Sentinels: map[string]error{
		"ErrCommit":         ErrCommit,
		"ErrCorrupt":        ErrCorrupt,
		"ErrCursorInvalid":  ErrCursorInvalid,
		"ErrKeyHeld":        ErrKeyHeld,
		"ErrNotLockable":    ErrNotLockable,
		"ErrLocked":         ErrLocked,
		"ErrPassUnknown":    ErrPassUnknown,
		"ErrRootPreserved":  ErrRootPreserved,
		"ErrSourceInactive": ErrSourceInactive,
		"ErrVideoMoved":     ErrVideoMoved,
	},
	Outside: map[string]string{
		"ErrCursorInvalid":  "the API pages by httpwire's sealed cursor, so statedb's own cursor never reaches the wire",
		"ErrCommit":         "a write the store failed to commit is subflux's own failure, never a client's code",
		"ErrCorrupt":        "a store that does not decode is subflux's own failure, never a client's code",
		"ErrKeyHeld":        "only the Begin* writes return it, which mediawrite answers as its ErrInvalidRef",
		"ErrLocked":         "only Open returns it",
		"ErrPassUnknown":    "only BeginPass, ObserveItems and FinishPass return it, and no endpoint calls them",
		"ErrRootPreserved":  "only the Begin* writes return it, which mediawrite answers as its ErrOrderUnavailable",
		"ErrSourceInactive": "only BeginPass, ObserveItems and FinishPass return it, and no endpoint calls them",
		"ErrVideoMoved":     "only the Begin* writes and MoveRecord return it, which mediawrite answers as its ErrExpectation",
	},
	Codes: []httpwire.OwnerCode{
		{Err: ErrNotLockable, Code: "not_lockable"},
	},
}
