//go:build !unix

package daemon

import (
	"errors"
	"net"
	"os"
)

func ownedByMe(os.FileInfo) bool { return true }

func lockFile(string) (*os.File, error) {
	return nil, errors.New("the Enodia daemon needs Linux or macOS")
}

func peerUID(*net.UnixConn) (int, bool, error) { return 0, false, nil }

// LowerPriority is not supported here.
func LowerPriority() error { return nil }

// openNoFollow opens path to read; the caller has checked with Lstat that
// it is a regular file.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }
