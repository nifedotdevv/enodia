package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// maxSocketPath is the longest socket path every supported system accepts
// (sun_path is 104 bytes on macOS and 108 on Linux, including the NUL).
const maxSocketPath = 103

// Repo identifies the repository a daemon serves. Every worktree of one
// repository shares its .git folder, so they all reach the same daemon.
type Repo struct {
	CommonDir string // the shared .git folder, absolute, symlinks resolved
	Root      string // the main worktree's folder, for display
}

// FindRepo returns the repository containing dir.
func FindRepo(ctx context.Context, g *gitx.Git, dir string) (Repo, error) {
	out, err := g.Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Repo{}, fmt.Errorf("not inside a git repository: %w", err)
	}
	common := filepath.Clean(strings.TrimSpace(string(out)))
	if resolved, err := filepath.EvalSymlinks(common); err == nil {
		common = resolved
	}
	root := common
	if filepath.Base(common) == ".git" {
		root = filepath.Dir(common)
	}
	return Repo{CommonDir: common, Root: root}, nil
}

// Key returns the short hash that names the repository's daemon files.
func (r Repo) Key() string {
	sum := sha256.Sum256([]byte(r.CommonDir))
	return hex.EncodeToString(sum[:])[:12]
}

// Paths are where a repository's daemon keeps its files, all outside the
// repository.
type Paths struct {
	RuntimeDir string // 0700: the socket and lock
	Socket     string // 0600
	Lock       string // held by the running daemon
	StateDir   string // 0700: the log
	Log        string
}

// DefaultPaths returns the paths for repo: the socket and lock in
// $XDG_RUNTIME_DIR/enodia (or, without it, a 0700 enodia-<uid> folder in
// the system temp folder), the log in $XDG_STATE_HOME/enodia/<key> (or
// ~/.local/state/enodia/<key>).
func DefaultPaths(repo Repo) (Paths, error) {
	key := repo.Key()
	runtimeDir := filepath.Join(os.TempDir(), fmt.Sprintf("enodia-%d", os.Getuid()))
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(xdg) {
		runtimeDir = filepath.Join(xdg, "enodia")
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, fmt.Errorf("finding a folder for the log: %w", err)
		}
		state = filepath.Join(home, ".local", "state")
	}
	stateDir := filepath.Join(state, "enodia", key)
	p := Paths{
		RuntimeDir: runtimeDir,
		Socket:     filepath.Join(runtimeDir, key+".sock"),
		Lock:       filepath.Join(runtimeDir, key+".lock"),
		StateDir:   stateDir,
		Log:        filepath.Join(stateDir, "daemon.log"),
	}
	if len(p.Socket) > maxSocketPath {
		return Paths{}, fmt.Errorf("socket path %s is %d bytes, over the %d-byte limit; set XDG_RUNTIME_DIR to a shorter folder",
			p.Socket, len(p.Socket), maxSocketPath)
	}
	return p, nil
}

// EnsurePrivateDir creates dir (and missing parents) with mode 0700 and
// makes sure it is a real folder owned by this user and closed to
// everyone else, tightening its mode if needed. A folder owned by another
// user is refused: it could not be trusted to hold the socket.
func EnsurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if !ownedByMe(info) {
		return fmt.Errorf("%s belongs to another user; refusing to use it", dir)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("making %s private: %w", dir, err)
		}
	}
	return nil
}

var errLocked = errors.New("locked by another process")
