// Package arr is what the Sonarr and Radarr adapters share: their error
// classifier, history cursor, tags, root folders and the poster's answer.
// arrapi v4's sonarr and radarr clients have no common type, so arr takes their
// values and functions, never a client.
package arr

import "github.com/cplieger/subflux/internal/errtext"

// ErrClient is arrapi's refusal of a source, whose own words can name the key.
var ErrClient = errtext.New("the client refuses the address or the key")
