package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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

// FindRepo returns the repository containing dir, as git sees it.
func FindRepo(ctx context.Context, g *gitx.Git, dir string) (Repo, error) {
	out, err := g.Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Repo{}, fmt.Errorf("not inside a git repository: %w", err)
	}
	return repoFromCommonDir(strings.TrimSpace(string(out))), nil
}

// FindRepoNoGit returns the repository containing dir without running
// git, for the hook path. Like git, it starts from dir with symlinks
// resolved and walks up to the first .git: a folder is the git folder
// itself; a file (a linked worktree or a submodule) holds a "gitdir:" line
// naming it. That folder's commondir file, if any, names the shared .git
// folder. For a main checkout, linked worktrees (absolute or relative
// paths), a bare repository's worktrees and symlinked folders it returns
// the same Repo as FindRepo; the tests check them side by side.
func FindRepoNoGit(dir string) (Repo, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Repo{}, err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for d := dir; ; d = filepath.Dir(d) {
		dotGit := filepath.Join(d, ".git")
		if info, err := os.Stat(dotGit); err == nil {
			switch {
			case info.IsDir() && isGitDir(dotGit):
				return repoFromCommonDir(commonDir(dotGit)), nil
			case info.Mode().IsRegular():
				gitDir, err := readGitFile(dotGit)
				if err != nil {
					return Repo{}, err
				}
				return repoFromCommonDir(commonDir(gitDir)), nil
			}
		}
		if filepath.Dir(d) == d {
			return Repo{}, fmt.Errorf("%s is not inside a git repository", dir)
		}
	}
}

// repoFromCommonDir is where FindRepo and FindRepoNoGit meet, so the
// daemon and the hook hash the same string into the socket path.
func repoFromCommonDir(common string) Repo {
	common = filepath.Clean(common)
	if resolved, err := filepath.EvalSymlinks(common); err == nil {
		common = resolved
	}
	root := common
	if filepath.Base(common) == ".git" {
		root = filepath.Dir(common)
	}
	return Repo{CommonDir: common, Root: root}
}

// isGitDir reports whether dir looks like a git folder. Git skips a .git
// folder without a HEAD and keeps walking up; so does FindRepoNoGit.
func isGitDir(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, "HEAD"))
	return err == nil
}

// maxGitFile bounds what is read of a .git file or a commondir file: each
// holds one path.
const maxGitFile = 64 << 10

// readGitFile returns the folder a .git file points to. Its "gitdir:"
// path is relative to the folder holding the file, unless absolute.
func readGitFile(path string) (string, error) {
	line, err := readSmallFile(path)
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok || target == "" {
		return "", fmt.Errorf("%s is not a gitdir file", path)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return target, nil
}

// commonDir returns the shared .git folder for a git folder: the one its
// commondir file names (relative to the git folder, unless absolute), or
// the folder itself.
func commonDir(gitDir string) string {
	line, err := readSmallFile(filepath.Join(gitDir, "commondir"))
	if err != nil || line == "" {
		return gitDir
	}
	if filepath.IsAbs(line) {
		return line
	}
	return filepath.Join(gitDir, line)
}

// readSmallFile returns a file's contents without trailing whitespace, as
// git reads .git and commondir files.
func readSmallFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxGitFile+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxGitFile {
		return "", fmt.Errorf("%s is too large to be a git pointer file", path)
	}
	return strings.TrimRight(string(data), " \t\r\n"), nil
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

// CheckPrivateDir reports whether dir is a real folder owned by this user
// and closed to everyone else, changing nothing. Clients check the
// socket's folder with it before dialling: EnsurePrivateDir makes the
// daemon refuse a folder another user made, but a client would otherwise
// still talk to whatever socket that user put there.
func CheckPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	switch {
	case !info.IsDir():
		return fmt.Errorf("%s is not a folder", dir)
	case !ownedByMe(info):
		return fmt.Errorf("%s belongs to another user", dir)
	case info.Mode().Perm()&0o077 != 0:
		return fmt.Errorf("%s is open to other users (mode %v)", dir, info.Mode().Perm())
	}
	return nil
}

var errLocked = errors.New("locked by another process")

// ResolvePath resolves symlinks in path as far as it exists: a hook's
// Write, or a claim, may name a file that does not exist yet, or even
// its folder.
func ResolvePath(path string) string {
	path = filepath.Clean(path)
	var rest []string
	for dir := path; ; dir = filepath.Dir(dir) {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				r = filepath.Join(r, rest[i])
			}
			return r
		} else if !errors.Is(err, os.ErrNotExist) {
			return path
		}
		if filepath.Dir(dir) == dir {
			return path
		}
		rest = append(rest, filepath.Base(dir))
	}
}
