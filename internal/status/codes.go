package status

import "github.com/cplieger/go/httpwire"

const jobNotOwned = "ErrJobNotOwned"

// Owner maps every sentinel the job calls the API makes (Keyed, Begin, Get,
// Cancel) return to the code the API answers for it, but ErrJobNotOwned, the
// one sentinel CancelOwner answers.
var Owner = &httpwire.Owner{
	Name: "status",
	Sentinels: map[string]error{
		"ErrJobUnrecorded":  ErrJobUnrecorded,
		"ErrKeyReused":      ErrKeyReused,
		"ErrJobCapacity":    ErrJobCapacity,
		"ErrNotCancellable": ErrNotCancellable,
		"ErrUnknownJob":     ErrUnknownJob,
		jobNotOwned:         ErrJobNotOwned,
	},
	Codes: []httpwire.OwnerCode{
		{Err: ErrKeyReused, Code: httpwire.CodeIdempotencyKeyReused},
		{Err: ErrJobCapacity, Code: "job_capacity"},
		{Err: ErrJobUnrecorded, Code: "job_unrecorded"},
		{Err: ErrUnknownJob, Code: "job_unknown"},
		{Err: ErrNotCancellable, Code: "job_not_cancellable"},
	},
	Outside: map[string]string{
		jobNotOwned: "only Cancel returns it; CancelOwner answers it on jobs.cancel",
	},
}

// CancelOwner answers Cancel's ErrJobNotOwned.
var CancelOwner = &httpwire.Owner{
	Name:      "status.cancel",
	Sentinels: map[string]error{jobNotOwned: ErrJobNotOwned},
	Codes:     []httpwire.OwnerCode{{Err: ErrJobNotOwned, Code: "job_not_owned"}},
}
