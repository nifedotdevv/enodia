package mergedriver

import "bytes"

// markerSize is the conflict markers' length in the merge Combine reads:
// long enough that no real file's line is taken for one.
const markerSize = 40

var (
	oursMarker   = bytes.Repeat([]byte("<"), markerSize)
	baseMarker   = bytes.Repeat([]byte("|"), markerSize)
	sepMarker    = bytes.Repeat([]byte("="), markerSize)
	theirsMarker = bytes.Repeat([]byte(">"), markerSize)
)

// hasMarker reports a line that could be taken for one of Combine's markers.
func hasMarker(b []byte) bool {
	for len(b) > 0 {
		var line []byte
		line, b = cutLine(b)
		for _, m := range [][]byte{oursMarker, baseMarker, sepMarker, theirsMarker} {
			if bytes.HasPrefix(line, m) {
				return true
			}
		}
	}
	return false
}

// combineHunks takes `git merge-file -p --diff3` output with markers of
// markerSize, and gives each conflict ours then theirs, both whole. ok is
// false if a conflict has base lines, or the output can't be read.
func combineHunks(merged []byte) (out []byte, hunks int, ok bool) {
	const (
		outside = iota
		ours
		base
		theirs
	)
	state := outside
	var mine, yours []byte
	for len(merged) > 0 {
		var line []byte
		line, merged = cutLine(merged)
		switch {
		case state == outside && bytes.HasPrefix(line, oursMarker):
			state, mine, yours = ours, nil, nil
		case state == ours && bytes.HasPrefix(line, baseMarker):
			state = base
		case state == base && bytes.HasPrefix(line, sepMarker):
			state = theirs
		case state == theirs && bytes.HasPrefix(line, theirsMarker):
			out = append(append(out, mine...), yours...)
			hunks++
			state = outside
		case state == ours:
			mine = append(mine, line...)
		case state == base:
			return nil, 0, false
		case state == theirs:
			yours = append(yours, line...)
		default:
			out = append(out, line...)
		}
	}
	return out, hunks, state == outside && hunks > 0
}
