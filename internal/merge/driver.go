package merge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/mergedriver"
)

// checkDriver is what a check runs in the merge driver's place: git's own
// text merge, so a check still sees every conflict.
const checkDriver = "git merge-file --diff-algorithm=histogram --marker-size=%L %A %O %B"

// driver is the merge driver's registration in a repository. The zero value
// is "not installed", and checks then run as they always have.
type driver struct {
	installed bool
	byDefault bool // merge.default names it
}

func findDriver(ctx context.Context, g *gitx.Git, dir string) (driver, error) {
	get := func(key string) (string, error) {
		out, err := g.Run(ctx, dir, "config", "--get", key)
		var gerr *gitx.Error
		if errors.As(err, &gerr) && gerr.ExitCode == 1 {
			return "", nil
		}
		return strings.TrimSuffix(string(out), "\n"), err
	}
	command, err := get("merge.enodia.driver")
	if err != nil || command == "" {
		return driver{}, err
	}
	def, err := get("merge.default")
	return driver{installed: true, byDefault: def == gitx.DefaultDriver}, err
}

// checkFrom returns the folder and environment to run a check of commit a
// in. merge-tree runs merge drivers, and they write temp files into the
// folder it runs from: with the driver installed that is a private temp
// folder, never a worktree. Committed attributes are then read from a's
// tree. done removes the folder.
func (d driver) checkFrom(ctx context.Context, g *gitx.Git, dir, a string) (run string, env []string, done func(), err error) {
	if !d.installed {
		return dir, nil, func() {}, nil
	}
	out, err := g.Run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", nil, nil, err
	}
	tmp, err := os.MkdirTemp("", "enodia-check-")
	if err != nil {
		return "", nil, nil, err
	}
	env = []string{
		"GIT_DIR=" + strings.TrimSuffix(string(out), "\n"),
		"GIT_ATTR_SOURCE=" + a,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=merge.enodia.driver",
		"GIT_CONFIG_VALUE_0=" + checkDriver,
	}
	return tmp, env, func() { os.RemoveAll(tmp) }, nil
}

// classify marks the content conflicts the driver would combine.
func (d driver) classify(ctx context.Context, g *gitx.Git, dir string, env []string, files []FileConflict) error {
	if !d.installed {
		return nil
	}
	for i, f := range files {
		if f.Type != ConflictContent || !regular(f.Base) || !regular(f.A) || !regular(f.B) {
			continue
		}
		additive, err := d.combines(ctx, g, dir, env, f)
		if err != nil {
			return fmt.Errorf("classifying %s: %w", f.Path, err)
		}
		if additive {
			files[i].Type = ConflictAdditive
		}
	}
	return nil
}

func regular(e Entry) bool { return e.Mode == "100644" || e.Mode == "100755" }

// combines reports whether the driver would keep both sides of f.
func (d driver) combines(ctx context.Context, g *gitx.Git, dir string, env []string, f FileConflict) (bool, error) {
	// From dir, so that the path is read from the repository's top.
	attrEnv := []string{}
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_ATTR_SOURCE=") {
			attrEnv = append(attrEnv, kv)
		}
	}
	out, err := g.RunWith(ctx, dir, gitx.Opts{Env: attrEnv}, "check-attr", "-z", "linguist-generated", "merge", "--", f.Path)
	if err != nil {
		return false, err
	}
	fields := strings.Split(string(out), "\x00")
	if len(fields) < 6 {
		return false, fmt.Errorf("check-attr answered %q", out)
	}
	generated, attr := fields[2], fields[5]
	if attr != gitx.DefaultDriver && !(attr == "unspecified" && d.byDefault) {
		return false, nil // another merge: not the driver's file
	}
	v := mergedriver.Version{Path: f.Path, Generated: generated == "set" || generated == "true"}
	for _, side := range []struct {
		e    Entry
		into *[]byte
	}{{f.Base, &v.Base}, {f.A, &v.Ours}, {f.B, &v.Theirs}} {
		if *side.into, err = g.Run(ctx, dir, "cat-file", "blob", side.e.Blob); err != nil {
			return false, err
		}
	}
	return mergedriver.Additive(v), nil
}
