package store

// Cause is why a video waits to be searched. The higher goes first.
type Cause int

// The causes.
const (
	// Scan is a whole read, or a file nobody has searched yet.
	Scan Cause = iota + 1
	// Import is a new download the source told of.
	Import
	// Item is a person's wish.
	Item
)
