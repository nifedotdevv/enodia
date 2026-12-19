package daemon

import (
	"bufio"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/nifedotdevv/enodia/internal/merge"
)

// The re-check: before a warning mentions a conflict, and before any
// block, the daemon makes sure the stored merge result is still current.
// It hashes the file as it is now in each worktree, in git's blob format,
// and reads each HEAD and the base's tip from their files: no git runs on
// the request path. If every input matches what merge-tree merged, the
// result is current, because merging the same inputs gives the same
// answer. The same hashing tells whether an agent's copy of a file is
// back to its base version, so it is no longer changing it.

// maxHashBytes is the largest file the re-check hashes. Facts about a
// larger file are never confirmed: no block, and no conflict in warnings.
const maxHashBytes = 4 << 20

// fileNow is a worktree file as it is now.
type fileNow struct {
	ok     bool   // false: cannot tell (unreadable, special, too large, or reached through a symlinked folder)
	exists bool   // there is a file (or symlink) at the path
	link   bool   // it is a symlink
	blob   string // its blob ID, in the hash asked for; "" if it does not exist
}

// hashWorktreeFile returns the file at rel in the worktree at root (which
// has its symlinks resolved), hashed as git would store it without
// filters: a regular file's bytes, a symlink's target. idLen picks SHA-1
// (40) or SHA-256 (64) IDs. It only reads: a special file such as a FIFO
// is never opened.
func hashWorktreeFile(root, rel string, idLen int) fileNow {
	full := filepath.Join(root, filepath.FromSlash(rel))
	if back, ok := within(root, full); !ok || back != rel || rel == "" {
		return fileNow{} // not a plain path inside the worktree
	}
	if dir := filepath.Dir(full); dir != root {
		resolved, err := filepath.EvalSymlinks(dir)
		switch {
		case missing(err):
			return fileNow{ok: true}
		case err != nil || resolved != dir:
			return fileNow{} // git would not reach a file through a symlinked folder
		}
	}
	info, err := os.Lstat(full)
	switch {
	case missing(err):
		return fileNow{ok: true}
	case err != nil:
		return fileNow{}
	}
	var data []byte
	link := false
	switch mode := info.Mode(); {
	case mode&fs.ModeSymlink != 0:
		target, err := os.Readlink(full)
		if err != nil {
			return fileNow{}
		}
		data, link = []byte(target), true
	case mode.IsDir():
		return fileNow{ok: true} // no file at the path, as git sees it
	case mode.IsRegular():
		if info.Size() > maxHashBytes {
			return fileNow{}
		}
		if data, err = readRegular(full); err != nil {
			return fileNow{}
		}
	default:
		return fileNow{}
	}
	var h hash.Hash
	switch idLen {
	case 40:
		h = sha1.New()
	case 64:
		h = sha256.New()
	default:
		return fileNow{}
	}
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return fileNow{ok: true, exists: true, link: link, blob: hex.EncodeToString(h.Sum(nil))}
}

// readRegular reads a regular file of at most maxHashBytes, refusing to
// follow a symlink or to wait on a special file put there since the
// Lstat.
func readRegular(path string) ([]byte, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxHashBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxHashBytes {
		return nil, errors.New("file too large")
	}
	return data, nil
}

// missing reports whether err says there is nothing at a path: it does
// not exist, or a folder on the way is a file.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// gitDirOf returns the git folder of the worktree at root: root/.git when
// it is a folder, or the folder its .git file names.
func gitDirOf(root string) (string, error) {
	dotGit := filepath.Join(root, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return dotGit, nil
	}
	return readGitFile(dotGit)
}

// errNoRef says a ref does not exist, as loose file or in packed-refs.
var errNoRef = errors.New("no such ref")

// maxRefDepth bounds how many symbolic refs are followed.
const maxRefDepth = 5

// headCommit returns the commit checked out in the worktree whose git
// folder is gitDir, read from files: its HEAD, then the ref HEAD names,
// loose or in packed-refs, in the shared .git folder common (every
// worktree of a repository shares it).
func headCommit(gitDir, common string) (string, error) {
	line, err := readSmallFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", err
	}
	if ref, ok := strings.CutPrefix(line, "ref: "); ok {
		return refCommit(gitDir, common, ref)
	}
	if isOID(line) {
		return line, nil // detached
	}
	return "", fmt.Errorf("%s: not a HEAD file", filepath.Join(gitDir, "HEAD"))
}

// refCommit returns the object a full ref name points to, following
// symbolic refs. Refs kept per worktree are read from gitDir, all others
// from the shared folder. A reftable repository has neither loose refs
// nor packed-refs, so its refs are never found: its facts never confirm.
func refCommit(gitDir, common, ref string) (string, error) {
	for range maxRefDepth {
		if !validRefName(ref) {
			return "", fmt.Errorf("%q is not a ref name Enodia reads", ref)
		}
		dir := common
		for _, p := range []string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"} {
			if strings.HasPrefix(ref, p) {
				dir = gitDir
			}
		}
		line, err := readSmallFile(filepath.Join(dir, filepath.FromSlash(ref)))
		switch {
		case err == nil:
			if next, ok := strings.CutPrefix(line, "ref: "); ok {
				ref = next
				continue
			}
			if isOID(line) {
				return line, nil
			}
			return "", fmt.Errorf("ref %s: unexpected contents", ref)
		case missing(err) || errors.Is(err, syscall.EISDIR):
			return packedRef(common, ref)
		default:
			return "", err
		}
	}
	return "", fmt.Errorf("ref %s: too many symbolic refs", ref)
}

// validRefName accepts a full ref name with no way out of the git folder.
func validRefName(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.ContainsAny(ref, "\x00\\") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// packedRef looks ref up in the shared folder's packed-refs, preferring a
// tag's peeled commit when the file records one.
func packedRef(common, ref string) (string, error) {
	f, err := os.Open(filepath.Join(common, "packed-refs"))
	if missing(err) {
		return "", errNoRef
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	found := ""
	for sc.Scan() {
		line := sc.Text()
		if found != "" {
			if peeled, ok := strings.CutPrefix(line, "^"); ok && isOID(peeled) {
				return peeled, nil
			}
			return found, nil
		}
		if oid, name, ok := strings.Cut(line, " "); ok && name == ref && isOID(oid) {
			found = oid
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if found != "" {
		return found, nil
	}
	return "", errNoRef
}

// revCommit resolves the base branch's name as git would for a short name
// (refs/<name>, then tags, branches and remotes), from files. An object ID
// is its own answer.
func revCommit(common, name string) (string, error) {
	if isOID(name) {
		return name, nil
	}
	var candidates []string
	if strings.HasPrefix(name, "refs/") {
		candidates = append(candidates, name)
	}
	candidates = append(candidates, "refs/"+name, "refs/tags/"+name, "refs/heads/"+name, "refs/remotes/"+name, "refs/remotes/"+name+"/HEAD")
	for _, ref := range candidates {
		if !validRefName(ref) {
			continue
		}
		commit, err := refCommit(common, common, ref)
		if !errors.Is(err, errNoRef) {
			return commit, err
		}
	}
	return "", fmt.Errorf("%s: %w", name, errNoRef)
}

// isOID reports whether s is a full SHA-1 or SHA-256 object ID.
func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// sideCheck is what one agent's side of a conflict must still be.
type sideCheck struct {
	name   string // for the log
	root   string // worktree folder, symlinks resolved
	gitDir string
	head   string      // the commit its snapshot started from
	file   string      // the conflicted path
	entry  merge.Entry // its version in the merge; empty: no file
}

// conflictCheck is what a stored conflict needs to still hold.
type conflictCheck struct {
	sides    []sideCheck // the caller's agent, and the other agent unless it is the base
	baseName string      // for a conflict with the base: its name, and
	baseTip  string      // the tip that was merged
}

// changeCheck is what tells an agent is still changing a file: its copy is
// not back to the file's version in its merge base.
type changeCheck struct {
	root     string
	file     string
	baseBlob string // the file's blob in the agent's merge base; "" if there was no file
	known    bool   // the change carries blob IDs; without them it is taken as still current
}

// rechecker runs the checks for one request, reading each file and HEAD
// at most once.
type rechecker struct {
	common, base string
	files        map[[2]string]fileNow
	heads        map[string]headNow
	tip          *headNow
}

type headNow struct {
	commit string
	err    error
}

func newRechecker(common, base string) *rechecker {
	return &rechecker{common: common, base: base, files: map[[2]string]fileNow{}, heads: map[string]headNow{}}
}

func (r *rechecker) file(root, rel string, idLen int) fileNow {
	k := [2]string{root, rel + "\x00" + strconv.Itoa(idLen)}
	f, ok := r.files[k]
	if !ok {
		f = hashWorktreeFile(root, rel, idLen)
		r.files[k] = f
	}
	return f
}

func (r *rechecker) head(gitDir string) headNow {
	h, ok := r.heads[gitDir]
	if !ok {
		h.commit, h.err = headCommit(gitDir, r.common)
		r.heads[gitDir] = h
	}
	return h
}

func (r *rechecker) baseTip() headNow {
	if r.tip == nil {
		var h headNow
		h.commit, h.err = revCommit(r.common, r.base)
		r.tip = &h
	}
	return *r.tip
}

// conflict reports whether a stored conflict is still current, and if not,
// why, for the log.
func (r *rechecker) conflict(c conflictCheck) (bool, string) {
	if len(c.sides) == 0 {
		return false, "no sides to check"
	}
	for _, s := range c.sides {
		if s.root == "" || s.gitDir == "" {
			return false, s.name + " is gone"
		}
		if h := r.head(s.gitDir); h.err != nil || h.commit != s.head {
			return false, s.name + "'s HEAD moved"
		}
		if ok, why := r.matches(s); !ok {
			return false, why
		}
	}
	if c.baseTip != "" {
		if h := r.baseTip(); h.err != nil || h.commit != c.baseTip {
			return false, c.baseName + " moved"
		}
	}
	return true, "current"
}

// matches compares one side's file with the version merged.
func (r *rechecker) matches(s sideCheck) (bool, string) {
	if s.entry.Mode == "160000" {
		return false, "a submodule cannot be checked"
	}
	if s.entry.Blob == "" { // the side had no file there
		f := r.file(s.root, s.file, 40)
		switch {
		case !f.ok:
			return false, "cannot read " + s.name + "'s copy"
		case f.exists:
			return false, s.name + "'s copy changed"
		}
		return true, ""
	}
	f := r.file(s.root, s.file, len(s.entry.Blob))
	switch {
	case !f.ok:
		return false, "cannot read " + s.name + "'s copy"
	case !f.exists || f.blob != s.entry.Blob || f.link != (s.entry.Mode == "120000"):
		return false, s.name + "'s copy changed"
	}
	return true, ""
}

// changing reports whether an agent is still changing a file: false only
// when its copy is known to be back to its merge base's version.
func (r *rechecker) changing(c changeCheck) bool {
	if !c.known {
		return true
	}
	idLen := len(c.baseBlob)
	if idLen == 0 {
		idLen = 40
	}
	f := r.file(c.root, c.file, idLen)
	switch {
	case !f.ok:
		return true // cannot tell: keep the fact
	case c.baseBlob == "":
		return f.exists
	}
	return !f.exists || f.blob != c.baseBlob
}
