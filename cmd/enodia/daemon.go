package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

const (
	readyEnv     = "ENODIA_READY_FD" // tells a background daemon where to report readiness
	startTimeout = 15 * time.Second  // the daemon reports ready within 10 s
	maxLogBytes  = 10 << 20          // a bigger log is moved to daemon.log.1 when the daemon starts
	dialTimeout  = 2 * time.Second
)

// flags parses a command's flags, reporting usage errors on stderr.
func (c *cli) flags(name string, args []string, define func(*flag.FlagSet)) bool {
	fs := flag.NewFlagSet("enodia "+name, flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	if define != nil {
		define(fs)
	}
	if err := fs.Parse(args); err != nil {
		return false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(c.stderr, "enodia %s: unexpected argument %q\n", name, fs.Arg(0))
		return false
	}
	return true
}

// locate finds the repository and its daemon's paths.
func (c *cli) locate(ctx context.Context) (daemon.Repo, daemon.Paths, bool) {
	repo, err := daemon.FindRepo(ctx, c.git, c.dir)
	if err != nil {
		fmt.Fprintln(c.stderr, "enodia: not inside a git repository")
		return daemon.Repo{}, daemon.Paths{}, false
	}
	paths, err := daemon.DefaultPaths(repo)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return daemon.Repo{}, daemon.Paths{}, false
	}
	return repo, paths, true
}

// ping returns the running daemon's ping, if one answers.
func ping(paths daemon.Paths) (daemon.Ping, bool) {
	cl, err := daemon.Dial(paths.Socket, dialTimeout)
	if err != nil {
		return daemon.Ping{}, false
	}
	defer cl.Close()
	p, err := cl.Ping()
	return p, err == nil
}

func (c *cli) up(args []string) int {
	var foreground bool
	if !c.flags("up", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&foreground, "foreground", false, "run attached, printing each result; Ctrl-C stops")
	}) {
		return 2
	}
	if foreground {
		return c.upForeground()
	}
	return c.upBackground()
}

// upForeground runs the daemon in this process until Ctrl-C or SIGTERM.
func (c *cli) upForeground() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := daemon.LowerPriority(); err != nil {
		fmt.Fprintf(c.stderr, "enodia: could not lower the daemon's priority: %v\n", err)
	}
	opts := daemon.Options{Dir: c.dir, Git: c.git, Version: version, Results: c.stdout, Log: c.stderr}
	if f := readyPipe(); f != nil { // started by `enodia up`: tell it when we are ready
		opts.Ready = func(p daemon.Ping) {
			fmt.Fprintf(f, "ready %d\n", p.PID)
			f.Close()
		}
	}
	if err := daemon.Run(ctx, opts); err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	return 0
}

// readyPipe returns the pipe a parent `enodia up` passed, if any.
func readyPipe() *os.File {
	if os.Getenv(readyEnv) != "3" {
		return nil
	}
	os.Unsetenv(readyEnv)
	closeOnExec(3) // git commands the daemon runs must not hold it open
	return os.NewFile(3, "enodia-ready")
}

// upBackground starts `enodia up --foreground` in a new session, with its
// output going to the log, and waits until it reports ready.
func (c *cli) upBackground() int {
	repo, paths, ok := c.locate(context.Background())
	if !ok {
		return 1
	}
	if p, ok := ping(paths); ok {
		fmt.Fprintf(c.stdout, "enodia is already running for %s (pid %d)\n", repo.Root, p.PID)
		return 0
	}
	// A bad setting would stop the daemon at once; say so here, plainly.
	if _, err := watcher.LoadConfig(context.Background(), c.git, c.dir); err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	if err := daemon.EnsurePrivateDir(paths.StateDir); err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	logf, err := openLog(paths.Log)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: opening the log: %v\n", err)
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		logf.Close()
		fmt.Fprintf(c.stderr, "enodia: finding the enodia binary: %v\n", err)
		return 1
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		logf.Close()
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	cmd := exec.Command(exe, "up", "--foreground")
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), readyEnv+"=3")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.ExtraFiles = []*os.File{pw} // fd 3 in the child
	detach(cmd)
	err = cmd.Start()
	pw.Close()
	logf.Close()
	if err != nil {
		pr.Close()
		fmt.Fprintf(c.stderr, "enodia: starting the daemon: %v\n", err)
		return 1
	}

	pid := cmd.Process.Pid // Release clears it
	line, timedOut := readLine(pr, startTimeout)
	pr.Close()
	switch {
	case strings.HasPrefix(line, "ready "):
		cmd.Process.Release()
		fmt.Fprintf(c.stdout, "enodia: running for %s (pid %d)\n  socket %s\n  log    %s\n", repo.Root, pid, paths.Socket, paths.Log)
		return 0
	case timedOut:
		cmd.Process.Release()
		fmt.Fprintf(c.stdout, "enodia: started for %s (pid %d); still taking first snapshots and merge checks\n  log %s\n", repo.Root, pid, paths.Log)
		return 0
	}
	cmd.Wait() // it exited before it was ready
	if p, ok := ping(paths); ok {
		fmt.Fprintf(c.stdout, "enodia is already running for %s (pid %d)\n", repo.Root, p.PID)
		return 0
	}
	fmt.Fprintf(c.stderr, "enodia: the daemon did not start. End of %s:\n%s", paths.Log, tail(paths.Log, 10))
	return 1
}

// openLog opens the log for appending, first moving a log over
// maxLogBytes to daemon.log.1.
func openLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogBytes {
		os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
}

// readLine reads one line from r, giving up after timeout.
func readLine(r io.Reader, timeout time.Duration) (line string, timedOut bool) {
	got := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(r).ReadString('\n')
		got <- strings.TrimSpace(s)
	}()
	select {
	case line := <-got:
		return line, false
	case <-time.After(timeout):
		return "", true
	}
}

// tail returns the last n lines of a file.
func tail(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.SplitAfter(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "") + "\n"
}

func (c *cli) down(args []string) int {
	if !c.flags("down", args, nil) {
		return 2
	}
	repo, paths, ok := c.locate(context.Background())
	if !ok {
		return 1
	}
	cl, err := daemon.Dial(paths.Socket, dialTimeout)
	if errors.Is(err, daemon.ErrNotRunning) {
		fmt.Fprintf(c.stdout, "enodia is not running for %s\n", repo.Root)
		return 0
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	defer cl.Close()
	p, err := cl.Ping()
	if err == nil {
		err = cl.Shutdown(10 * time.Second)
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: stopping the daemon: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.stdout, "enodia: stopped (pid %d)\n", p.PID)
	return 0
}
