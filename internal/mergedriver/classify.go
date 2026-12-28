// Package mergedriver is Enodia's git merge driver: it combines two sides'
// additions when that is safe, and otherwise leaves the conflict git would
// have left. It runs during the user's own git merge, with nothing to check
// the result, so anything in doubt stays a conflict.
package mergedriver

import (
	"bytes"
	"path"
	"strings"
)

// Version is one file's three versions in a merge.
type Version struct {
	Path               string // in the repository, slash separated
	Base, Ours, Theirs []byte
	// Generated is set when the path has the linguist-generated attribute.
	Generated bool
}

// Excluded says why a file is never combined, whatever its conflicts hold,
// or "" if it may be.
func Excluded(v Version) string {
	switch {
	case len(v.Base) == 0:
		// Both sides created it (add/add): every line of each is
		// "added", and keeping both gives the file twice over.
		return "no base"
	case isBinary(v.Base) || isBinary(v.Ours) || isBinary(v.Theirs):
		return "binary"
	case isLockfile(v.Path):
		return "lockfile"
	case v.Generated || isGenerated(v.Base) || isGenerated(v.Ours) || isGenerated(v.Theirs):
		return "generated"
	}
	return ""
}

// Additive reports whether v may be combined: it is not excluded, every
// version ends with a newline, and each side only added lines, anywhere in
// the file: every base line is still in it, in order.
func Additive(v Version) bool {
	if Excluded(v) != "" {
		return false
	}
	for _, b := range [][]byte{v.Base, v.Ours, v.Theirs} {
		if len(b) > 0 && b[len(b)-1] != '\n' {
			return false
		}
	}
	return onlyAdds(v.Base, v.Ours) && onlyAdds(v.Base, v.Theirs)
}

// onlyAdds reports whether base's lines are a subsequence of side's: side is
// base with lines added, none removed or changed.
func onlyAdds(base, side []byte) bool {
	for len(base) > 0 {
		var want []byte
		want, base = cutLine(base)
		for {
			if len(side) == 0 {
				return false
			}
			var got []byte
			got, side = cutLine(side)
			if bytes.Equal(got, want) {
				break
			}
		}
	}
	return true
}

// cutLine splits b after its first newline.
func cutLine(b []byte) (line, rest []byte) {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i+1], b[i+1:]
	}
	return b, nil
}

func isBinary(b []byte) bool { return bytes.IndexByte(b, 0) >= 0 }

// lockfiles are the lockfile names that don't end in ".lock".
var lockfiles = map[string]bool{
	"package-lock.json": true, "npm-shrinkwrap.json": true, "pnpm-lock.yaml": true,
	"bun.lockb": true, "go.sum": true, "go.work.sum": true, "packages.lock.json": true,
	"Package.resolved": true, "gradle.lockfile": true, ".terraform.lock.hcl": true,
}

func isLockfile(p string) bool {
	name := path.Base(p)
	return lockfiles[name] || strings.HasSuffix(name, ".lock")
}

// isGenerated reports a generator's mark: Go's "Code generated ... DO NOT
// EDIT." line, or "@generated".
func isGenerated(b []byte) bool {
	if bytes.Contains(b, []byte("@generated")) {
		return true
	}
	for len(b) > 0 {
		var line []byte
		line, b = cutLine(b)
		if i := bytes.Index(line, []byte("Code generated ")); i >= 0 && bytes.Contains(line[i:], []byte("DO NOT EDIT")) {
			return true
		}
	}
	return false
}
