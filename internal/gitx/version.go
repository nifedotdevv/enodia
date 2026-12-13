package gitx

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MinVersion is the oldest git Enodia supports: merge-tree --write-tree
// needs 2.38.
var MinVersion = Version{Major: 2, Minor: 38}

// Version is a git major.minor version.
type Version struct {
	Major, Minor int
}

func (v Version) String() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }

// AtLeast reports whether v is the same as or newer than min.
func (v Version) AtLeast(min Version) bool {
	if v.Major != min.Major {
		return v.Major > min.Major
	}
	return v.Minor >= min.Minor
}

var versionRe = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// ParseVersion reads the output of `git --version`, such as
// "git version 2.38.1.windows.1" or "git version 2.37.0 (Apple Git-136)".
func ParseVersion(s string) (Version, error) {
	m := versionRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, errors.New("unrecognised git version string")
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return Version{}, err
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return Version{}, err
	}
	return Version{Major: major, Minor: minor}, nil
}
