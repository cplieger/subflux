package mediawrite

import "github.com/cplieger/go/httpwire"

// Owner maps every sentinel the API-called exports return (List, Current,
// Retime, Delete, Correct, OpenVideo, DecodeRef, ValidName) to the code the API answers
// for it; timing's, which they pass on, are timing.Owner's.
var Owner = &httpwire.Owner{
	Name: "mediawrite",
	Sentinels: map[string]error{
		"ErrInvalidRef":       ErrInvalidRef,
		"ErrExpectation":      ErrExpectation,
		"ErrPathPending":      ErrPathPending,
		"ErrNameContended":    ErrNameContended,
		"ErrNameFine":         ErrNameFine,
		"ErrRenameUnsafe":     ErrRenameUnsafe,
		"ErrOutsideRoot":      ErrOutsideRoot,
		"ErrRootUnavailable":  ErrRootUnavailable,
		"ErrOrderUnavailable": ErrOrderUnavailable,
		"ErrVideoGone":        ErrVideoGone,
		"ErrDenied":           ErrDenied,
	},
	Codes: []httpwire.OwnerCode{
		{Err: ErrInvalidRef, Code: httpwire.CodeNotFound},
		{Err: ErrExpectation, Code: httpwire.CodeStaleVersion},
		{Err: ErrPathPending, Code: "write_pending"},
		{Err: ErrNameContended, Code: "name_taken"},
		{Err: ErrNameFine, Code: "name_fine"},
		{Err: ErrRenameUnsafe, Code: "rename_unsafe"},
		{Err: ErrOutsideRoot, Code: "outside_root"},
		{Err: ErrRootUnavailable, Code: "media_root_unavailable"},
		{Err: ErrOrderUnavailable, Code: "order_unavailable"},
		{Err: ErrVideoGone, Code: "video_gone"},
		{Err: ErrDenied, Code: "media_denied"},
	},
}
