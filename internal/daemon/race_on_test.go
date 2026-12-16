//go:build race

package daemon

// raceEnabled: the race detector slows everything, so sub-millisecond
// targets are logged but not checked.
const raceEnabled = true
