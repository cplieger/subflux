//go:build !race

package statedb

// raceDetector reports a race-detector build; this build has none.
const raceDetector = false
