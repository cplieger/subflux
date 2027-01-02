package statedb

import "github.com/cplieger/go/httpwire"

// Owner maps every sentinel the store's calls return to the code the API answers
// for it.
var Owner = &httpwire.Owner{
	Name: "statedb",
	Sentinels: map[string]error{
		"ErrCommit":          ErrCommit,
		"ErrConnectionsFull": ErrConnectionsFull,
		"ErrNoConnection":    ErrNoConnection,
		"ErrNoRound":         ErrNoRound,
		"ErrStaleConnection": ErrStaleConnection,
		"ErrCorrupt":         ErrCorrupt,
		"ErrKeyHeld":         ErrKeyHeld,
		"ErrBarred":          ErrBarred,
		"ErrNotBarred":       ErrNotBarred,
		"ErrNotFetched":      ErrNotFetched,
		"ErrNotLockable":     ErrNotLockable,
		"ErrLocked":          ErrLocked,
		"ErrRootPreserved":   ErrRootPreserved,
		"ErrSourceInactive":  ErrSourceInactive,
		"ErrVideoMoved":      ErrVideoMoved,
		"ErrWriting":         ErrWriting,
	},
	Outside: map[string]string{
		"ErrConnectionsFull": "only the calls of a source or a media server return it, and they word it",
		"ErrNoConnection":    "only the calls of a source or a media server return it, which say which of the two is not there",
		"ErrStaleConnection": "only the calls of a source or a media server return it, and they word it",
		"ErrBarred":          "only the Begin* writes return it, which mediawrite answers as its ErrExpectation",
		"ErrCommit":          "a write the store failed to commit is subflux's own failure, never a client's code",
		"ErrCorrupt":         "a store that does not decode is subflux's own failure, never a client's code",
		"ErrKeyHeld":         "only the Begin* writes return it, which mediawrite answers as its ErrInvalidRef",
		"ErrLocked":          "only Open returns it",
		"ErrRootPreserved":   "only the Begin* writes return it, which mediawrite answers as its ErrOrderUnavailable",
		"ErrSourceInactive":  "only the reading of a source returns it, and no endpoint calls that",
		"ErrVideoMoved":      "only the Begin* writes and MoveRecord return it, which mediawrite answers as its ErrExpectation",
		"ErrWriting":         "only the reading of a source returns it, and no endpoint calls that",
	},
	Codes: []httpwire.OwnerCode{
		{Err: ErrNotLockable, Code: "not_lockable"},
		{Err: ErrNotBarred, Code: "not_barred"},
		{Err: ErrNotFetched, Code: "not_fetched"},
		{Err: ErrNoRound, Code: "round_unknown"},
	},
}
