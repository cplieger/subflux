// Package servertest is the contract suite every mediaserver adapter passes
// over its server's recorded answers, and the spelling-table case over a
// server's recorded ingest probe.
package servertest

import "github.com/cplieger/subflux/internal/mediaserver"

// Case is one of the suite's cases; a harness serves each from its kind's
// recorded answers.
type Case string

// The suite's cases.
const (
	// Episodes is two episodes of one show, each in its own file.
	Episodes Case = "two episodes under one show"
	// OneFile is one file holding two episodes.
	OneFile Case = "two episodes in one file"
	// Versions is two files of one movie, each with its own sidecars.
	Versions Case = "two versions of one movie"
	// Miss is a video the server has no item for.
	Miss Case = "a miss"
	// Pair is one title with a copy in x/Movies and another in y/Movies.
	Pair Case = "the x and y Movies pair"
	// Owners is a video in a folder two libraries own, then one in a
	// library nested in another's folder.
	Owners Case = "two libraries owning one folder and a nested library"
)

// Library is what a harness's server holds for one case, in subflux's
// terms: subflux's roots, each pairing by name with one of the server's
// library folders, the directories inside them that a library nested in
// another's folder is, and the case's videos in the case's order.
type Library struct {
	Roots  []string
	Dirs   []string
	Videos []Video
}

// Video is one video of a case as the recording has it: subflux's path and
// the server's, and the server's sidecar labels for it, or Miss when the
// server finds no item for it.
type Video struct {
	Miss          *Missed
	Local, Server string
	Labels        []mediaserver.Label
}

// Missed is how a kind answers for a video it finds no item for: NotHeld
// when the server's answer proves it holds none, so no refresh is sent;
// otherwise the refresh is sent all the same, and Err is the cause the
// labels line gives.
type Missed struct {
	Err     string
	NotHeld bool
}
