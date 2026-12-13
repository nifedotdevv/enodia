package daemon

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// peerUID returns the user ID of the process at the other end of c,
// from the kernel (SO_PEERCRED), so it cannot be faked.
func peerUID(c *net.UnixConn) (int, bool, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, false, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, false, err
	}
	if credErr != nil {
		return 0, false, credErr
	}
	return int(cred.Uid), true, nil
}

// LowerPriority sets the process's nice value to 10, so Enodia's
// background work (and the git commands it runs) yields to the agents.
// On Linux each thread has its own nice value and new threads inherit
// their creator's, so every current thread is changed. It never raises
// priority: threads already at 10 or nicer are left alone.
func LowerPriority() error {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return err
	}
	var firstErr error
	for _, t := range tasks {
		tid, err := strconv.Atoi(t.Name())
		if err != nil {
			continue
		}
		// The raw syscall returns 20 - nice.
		if prio, err := syscall.Getpriority(syscall.PRIO_PROCESS, tid); err == nil && 20-prio >= 10 {
			continue
		}
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, tid, 10); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("lowering priority of thread %s: %w", filepath.Base(t.Name()), err)
		}
	}
	return firstErr
}
