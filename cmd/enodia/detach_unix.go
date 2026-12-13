//go:build unix

package main

import (
	"os/exec"
	"syscall"
)

// detach starts cmd in a new session, away from this terminal, so closing
// the terminal does not stop it.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func closeOnExec(fd int) { syscall.CloseOnExec(fd) }
