//go:build race

package statedb

// raceDetector reports a race-detector build, whose instrumentation sets
// any wall-time measurement of the store.
const raceDetector = true
