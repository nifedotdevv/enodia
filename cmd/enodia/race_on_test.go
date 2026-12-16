//go:build race

package main

// raceEnabled: the race detector slows everything, so timing targets are
// logged but not checked.
const raceEnabled = true
