// Package gitx is the only place Enodia runs git.
//
// Every call goes through an allowlist of subcommands, so the daemon cannot
// edit files, switch branches, move refs, commit to a branch or push. add
// and read-tree run only against a temporary index named by
// GIT_INDEX_FILE, never the repository's real index; commit-tree runs only
// with --no-gpg-sign, so it never asks for a signing key. Beyond that temp
// index, the only writes are git objects. Each call has a timeout, never prompts, and runs with an
// environment cleaned of variables that would point git at another
// repository.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultTimeout bounds every git call when Git.Timeout is zero.
const DefaultTimeout = 5 * time.Second

// Git runs git commands. The zero value is ready to use.
type Git struct {
	// Bin is the git executable; "git" (looked up in PATH) if empty.
	Bin string
	// Timeout bounds each call; DefaultTimeout if zero.
	Timeout time.Duration
	// Env holds extra KEY=VALUE entries added to every call, after the
	// inherited environment. Tests use it to isolate git config.
	Env []string
}

// New returns a Git with default settings.
func New() *Git { return &Git{} }

// allowed lists the subcommands gitx may run. A true value means the
// subcommand writes to an index and needs a temporary GIT_INDEX_FILE.
var allowed = map[string]bool{
	"worktree":     false, // "worktree list" only; checked below
	"rev-parse":    false,
	"merge-base":   false,
	"diff":         false,
	"ls-files":     false,
	"status":       false,
	"read-tree":    true,
	"add":          true,
	"write-tree":   false,
	"merge-tree":   false,
	"cat-file":     false,
	"check-ignore": false,
	"commit-tree":  false, // only with --no-gpg-sign; checked below
	"config":       false, // only "config --get <key>"; checked below
}

// strippedEnv lists inherited variables that would point git at a different
// repository, index or config than the one we name. They are removed so
// that, for example, running Enodia from inside a git hook cannot redirect
// it to the hook's repository or index.
var strippedEnv = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_NAMESPACE",
	"GIT_PREFIX",
	"GIT_CONFIG_PARAMETERS",
	"GIT_CONFIG_COUNT",
	"GIT_EXTERNAL_DIFF",
}

// Error is returned when git fails or a command is refused.
type Error struct {
	Dir      string
	Args     []string
	Stderr   string
	ExitCode int // git's exit status; -1 if git did not run or did not exit normally
	Err      error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "git %s", strings.Join(e.Args, " "))
	if e.Dir != "" {
		fmt.Fprintf(&b, " (in %s)", e.Dir)
	}
	fmt.Fprintf(&b, ": %v", e.Err)
	if s := strings.TrimSpace(e.Stderr); s != "" {
		fmt.Fprintf(&b, ": %s", s)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// ErrNotAllowed is wrapped by errors for commands outside the allowlist.
var ErrNotAllowed = errors.New("command not allowed")

// Opts adjusts a single call.
type Opts struct {
	// Env holds extra KEY=VALUE entries for this call, after Git.Env.
	// add and read-tree require it (or Git.Env) to name a temporary
	// GIT_INDEX_FILE.
	Env []string
	// Timeout bounds this call; Git.Timeout (or DefaultTimeout) if zero.
	Timeout time.Duration
	// Stdin is fed to git's standard input; git reads an empty input if nil.
	Stdin []byte
}

// Run runs `git -C dir args...` and returns its stdout. When git exits
// non-zero, the error is an *Error carrying the exit code and stdout is
// still returned, for commands such as merge-tree that report results
// through the exit code.
func (g *Git) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return g.RunWith(ctx, dir, Opts{}, args...)
}

// RunWith is Run with per-call options.
func (g *Git) RunWith(ctx context.Context, dir string, opts Opts, args ...string) ([]byte, error) {
	callEnv := append(append([]string{}, g.Env...), opts.Env...)
	if err := checkAllowed(args, callEnv); err != nil {
		return nil, &Error{Dir: dir, Args: args, ExitCode: -1, Err: err}
	}
	return g.exec(ctx, dir, callEnv, opts.Timeout, opts.Stdin, append([]string{"-C", dir}, args...))
}

// Version runs `git --version` and parses the result.
func (g *Git) Version(ctx context.Context) (Version, error) {
	out, err := g.exec(ctx, "", g.Env, 0, nil, []string{"--version"})
	if err != nil {
		return Version{}, err
	}
	return ParseVersion(string(out))
}

func (g *Git) exec(ctx context.Context, dir string, env []string, timeout time.Duration, stdin []byte, argv []string) ([]byte, error) {
	if timeout <= 0 {
		timeout = g.Timeout
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	bin := g.Bin
	if bin == "" {
		bin = "git"
	}
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Env = buildEnv(os.Environ(), env)
	cmd.WaitDelay = time.Second // don't hang on pipes after a kill
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// argv starts with "-C dir" for repository commands; report the rest.
	shown := argv
	if len(shown) >= 2 && shown[0] == "-C" {
		shown = shown[2:]
	}
	if err := cmd.Run(); err != nil {
		code := -1
		var exitErr *exec.ExitError
		if ctxErr := ctx.Err(); errors.Is(ctxErr, context.DeadlineExceeded) {
			err = fmt.Errorf("timed out after %s", timeout)
		} else if ctxErr != nil {
			err = ctxErr
		} else if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		}
		return stdout.Bytes(), &Error{Dir: dir, Args: shown, Stderr: stderr.String(), ExitCode: code, Err: err}
	}
	return stdout.Bytes(), nil
}

// buildEnv returns the inherited environment without strippedEnv entries,
// plus fixed settings, plus extra (later entries win).
func buildEnv(inherited, extra []string) []string {
	env := make([]string, 0, len(inherited)+len(extra)+3)
	for _, kv := range inherited {
		if !isStripped(envKey(kv)) {
			env = append(env, kv)
		}
	}
	env = append(env,
		"GIT_OPTIONAL_LOCKS=0",  // status must not refresh the real index
		"GIT_TERMINAL_PROMPT=0", // never prompt
		"LC_ALL=C",              // stable, parseable messages
	)
	return append(env, extra...)
}

func isStripped(key string) bool {
	if strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
		return true
	}
	for _, s := range strippedEnv {
		if key == s {
			return true
		}
	}
	return false
}

func envKey(kv string) string {
	k, _, _ := strings.Cut(kv, "=")
	return k
}

// envValue returns the last value of key in env, as exec would use it.
func envValue(env []string, key string) (string, bool) {
	val, found := "", false
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			val, found = v, true
		}
	}
	return val, found
}

func checkAllowed(args, env []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: no subcommand", ErrNotAllowed)
	}
	sub := args[0]
	needsTempIndex, ok := allowed[sub]
	if !ok {
		return fmt.Errorf("%w: %q is not on the allowlist", ErrNotAllowed, sub)
	}
	if sub == "worktree" && (len(args) < 2 || args[1] != "list") {
		return fmt.Errorf("%w: only \"worktree list\" is allowed", ErrNotAllowed)
	}
	if sub == "config" {
		if err := checkConfig(args[1:]); err != nil {
			return err
		}
	}
	noSign := false
	for _, a := range args[1:] {
		if a == "--output" || strings.HasPrefix(a, "--output=") {
			return fmt.Errorf("%w: --output writes a file", ErrNotAllowed)
		}
		if sub == "commit-tree" {
			if a == "--no-gpg-sign" {
				noSign = true
			}
			if strings.HasPrefix(a, "-S") || strings.HasPrefix(a, "--gpg-sign") {
				return fmt.Errorf("%w: commit-tree must not sign", ErrNotAllowed)
			}
		}
	}
	if sub == "commit-tree" && !noSign {
		return fmt.Errorf("%w: commit-tree needs --no-gpg-sign", ErrNotAllowed)
	}
	if needsTempIndex {
		if err := checkTempIndex(env); err != nil {
			return fmt.Errorf("%w: %s needs a temporary index: %v", ErrNotAllowed, sub, err)
		}
	}
	return nil
}

// checkConfig allows config only to read one key:
// `config [--type=bool|--type=int] [-z] --get <key>`. Every other form,
// including any that writes or names another config file, is refused.
func checkConfig(args []string) error {
	get := false
	var keys []string
	for _, a := range args {
		switch {
		case a == "--get":
			get = true
		case a == "--type=bool", a == "--type=int", a == "-z", a == "--null":
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("%w: config option %q", ErrNotAllowed, a)
		default:
			keys = append(keys, a)
		}
	}
	if !get || len(keys) != 1 {
		return fmt.Errorf("%w: only \"config --get <key>\" is allowed", ErrNotAllowed)
	}
	return nil
}

// checkTempIndex requires GIT_INDEX_FILE to be an absolute path inside the
// system temp folder, so add and read-tree can never write the real index.
func checkTempIndex(env []string) error {
	path, ok := envValue(env, "GIT_INDEX_FILE")
	if !ok || path == "" {
		return errors.New("GIT_INDEX_FILE is not set")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("GIT_INDEX_FILE %q is not absolute", path)
	}
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(tmp, filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("GIT_INDEX_FILE %q is not inside %s", path, tmp)
	}
	return nil
}
