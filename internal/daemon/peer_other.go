//go:build unix && !linux

package daemon

import (
	"net"
	"syscall"
)

// peerUID is not checked outside Linux; the socket's 0600 mode and its
// 0700 folder keep other users out.
func peerUID(*net.UnixConn) (int, bool, error) { return 0, false, nil }

// LowerPriority sets the process's nice value to 10 (process-wide outside
// Linux), so Enodia's background work yields to the agents.
func LowerPriority() error {
	if prio, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0); err == nil && prio >= 10 {
		return nil
	}
	return syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)
}
