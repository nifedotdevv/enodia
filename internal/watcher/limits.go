package watcher

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// ErrWatchLimit is wrapped by the error Engine.Run returns when the
// operating system will not allow more file watches. Enodia never falls
// back to polling; the limit has to be raised.
var ErrWatchLimit = errors.New("file watch limit reached")

func isWatchLimit(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EMFILE)
}

// watchLimitError explains which limit was hit and how to raise it.
func watchLimitError(path string, err error) error {
	where := ""
	if path != "" {
		where = " while watching " + path
	}
	switch {
	case runtime.GOOS == "linux" && errors.Is(err, syscall.ENOSPC):
		return fmt.Errorf("%w%s: the inotify watch limit (fs.inotify.max_user_watches = %s) is used up. "+
			"Raise it with `sudo sysctl fs.inotify.max_user_watches=524288`, and keep it after a reboot with "+
			"`echo fs.inotify.max_user_watches=524288 | sudo tee /etc/sysctl.d/60-enodia.conf` (%v)",
			ErrWatchLimit, where, procValue("/proc/sys/fs/inotify/max_user_watches"), err)
	case runtime.GOOS == "linux" && errors.Is(err, syscall.EMFILE):
		return fmt.Errorf("%w%s: too many inotify instances (fs.inotify.max_user_instances = %s). "+
			"Raise it with `sudo sysctl fs.inotify.max_user_instances=1024`, and keep it after a reboot with "+
			"`echo fs.inotify.max_user_instances=1024 | sudo tee /etc/sysctl.d/60-enodia.conf` (%v)",
			ErrWatchLimit, where, procValue("/proc/sys/fs/inotify/max_user_instances"), err)
	default:
		return fmt.Errorf("%w%s: too many open files. Raise the open-file limit, for example with "+
			"`ulimit -n 65536` in the shell that starts Enodia (%v)", ErrWatchLimit, where, err)
	}
}

func procValue(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}
