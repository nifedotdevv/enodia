package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/mergedriver"
)

// minMergeGit is the oldest git the merge driver is installed with: older
// ones don't give a driver the conflict labels (%S %X %Y), and their
// merge-file has no histogram diff.
var minMergeGit = gitx.Version{Major: 2, Minor: 44}

const (
	driverName = "Enodia: keep both sides' additions"
	// The block of patterns in info/attributes. attrBeginJoined starts it
	// when install had to end the file's last line first, so that
	// uninstall can take that newline out again.
	attrBegin       = "# enodia install merge-driver\n"
	attrBeginJoined = "# enodia install merge-driver (after an unfinished line)\n"
	attrEnd         = "# end of enodia install merge-driver\n"
)

// installMergeDriver registers the merge driver in the repository's own
// config: for every file with no merge attribute of its own when patterns is
// empty, and otherwise for those patterns, in info/attributes.
func (c *cli) installMergeDriver(patterns []string) int {
	ctx := context.Background()
	fail := func(format string, a ...any) int {
		fmt.Fprintf(c.stderr, "enodia install merge-driver: "+format+"\n", a...)
		return 1
	}
	for _, p := range patterns {
		if p == "" || strings.ContainsFunc(p, unicode.IsSpace) || strings.ContainsAny(p[:1], `-#!"[`) {
			fmt.Fprintf(c.stderr, "enodia install merge-driver: %q is not a pattern install can write\n", p)
			return 2
		}
	}
	v, err := c.git.Version(ctx)
	if err != nil {
		return fail("%v", err)
	}
	if !v.AtLeast(minMergeGit) {
		return fail("git %s is too old for the merge driver; need %s or newer", v, minMergeGit)
	}
	repo, err := daemon.FindRepo(ctx, c.git, c.dir)
	if err != nil {
		return fail("%v", err)
	}
	exe, err := c.executable()
	if err != nil {
		return fail("finding the enodia binary: %v", err)
	}
	current, err := c.gitConfig(ctx, "merge.default")
	if err != nil {
		return fail("%v", err)
	}
	if len(patterns) == 0 && current != "" && current != gitx.DefaultDriver {
		return fail("merge.default is already %q, and it is not replaced. Name the files instead: enodia install merge-driver '*.go' '*.md'", current)
	}

	for key, value := range map[string]string{
		"merge.enodia.name":      driverName,
		"merge.enodia.driver":    mergedriver.Command(exe),
		"merge.enodia.recursive": "text",
	} {
		if err := c.setConfig(ctx, key, value); err != nil {
			return fail("%v", err)
		}
	}
	if len(patterns) == 0 {
		if current == "" {
			if err := c.setConfig(ctx, "merge.default", gitx.DefaultDriver); err != nil {
				return fail("%v", err)
			}
		}
	} else if err := c.unsetDefault(ctx); err != nil {
		return fail("%v", err)
	}
	if err := writeAttributes(repo.CommonDir, patterns); err != nil {
		return fail("%v", err)
	}

	fmt.Fprintf(c.stdout, "enodia: installed the merge driver in %s\n", filepath.Join(repo.CommonDir, "config"))
	if len(patterns) == 0 {
		fmt.Fprintln(c.stdout, "  files:    every file with no merge attribute of its own (merge.default)")
	} else {
		fmt.Fprintf(c.stdout, "  files:    %s, in %s; for these it overrides any merge= in .gitattributes\n",
			strings.Join(patterns, " "), filepath.Join(repo.CommonDir, "info", "attributes"))
	}
	fmt.Fprintln(c.stdout, "  combines: conflicts where both sides only added lines; binaries, lockfiles and generated files stay conflicts\n"+
		"  review:   git merge names every file it combined")
	if isTemporary(exe) {
		fmt.Fprintf(c.stdout, "warning: %s looks like a temporary build; merges fall back to git's own once it is removed.\n", exe)
	}
	return 0
}

// uninstallMergeDriver removes exactly what installMergeDriver added.
func (c *cli) uninstallMergeDriver() int {
	ctx := context.Background()
	fail := func(err error) int {
		fmt.Fprintf(c.stderr, "enodia uninstall merge-driver: %v\n", err)
		return 1
	}
	repo, err := daemon.FindRepo(ctx, c.git, c.dir)
	if err != nil {
		return fail(err)
	}
	removed := false
	if local, err := c.gitConfig(ctx, "merge.default", "--local"); err != nil {
		return fail(err)
	} else if local == gitx.DefaultDriver {
		if err := c.unsetDefault(ctx); err != nil {
			return fail(err)
		}
		removed = true
	}
	for _, key := range []string{"merge.enodia.name", "merge.enodia.driver", "merge.enodia.recursive"} {
		value, err := c.gitConfig(ctx, key, "--local")
		if err != nil {
			return fail(err)
		}
		if value == "" {
			continue
		}
		if _, err := c.git.Run(ctx, c.dir, "config", "--local", "--unset", key); err != nil {
			return fail(err)
		}
		removed = true
	}
	had, err := hasAttributes(repo.CommonDir)
	if err != nil {
		return fail(err)
	}
	if err := writeAttributes(repo.CommonDir, nil); err != nil {
		return fail(err)
	}
	if removed || had {
		fmt.Fprintln(c.stdout, "enodia: removed the merge driver")
	} else {
		fmt.Fprintln(c.stdout, "enodia: the merge driver is not installed in this repository")
	}
	return 0
}

// gitConfig reads a config key; "" if it is not set.
func (c *cli) gitConfig(ctx context.Context, key string, scope ...string) (string, error) {
	args := append(append([]string{"config"}, scope...), "--get", key)
	out, err := c.git.Run(ctx, c.dir, args...)
	var ge *gitx.Error
	if errors.As(err, &ge) && ge.ExitCode == 1 {
		return "", nil
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

func (c *cli) setConfig(ctx context.Context, key, value string) error {
	_, err := c.git.Run(ctx, c.dir, "config", "--local", key, value)
	return err
}

// unsetDefault removes merge.default from the repository's config if it
// names Enodia's driver.
func (c *cli) unsetDefault(ctx context.Context) error {
	local, err := c.gitConfig(ctx, "merge.default", "--local")
	if err != nil || local != gitx.DefaultDriver {
		return err
	}
	_, err = c.git.Run(ctx, c.dir, "config", "--local", "--unset", "merge.default", "^"+gitx.DefaultDriver+"$")
	return err
}

// writeAttributes puts the patterns' block in info/attributes in place of
// any earlier one; with no patterns it only removes it. A file left empty is
// removed.
func writeAttributes(commonDir string, patterns []string) error {
	_, err := updateFile(filepath.Join(commonDir, "info", "attributes"), func(old []byte, exists bool) ([]byte, bool, error) {
		out, err := cutBlock(old)
		if err != nil {
			return nil, false, err
		}
		if len(patterns) > 0 {
			begin := attrBegin
			if len(out) > 0 && out[len(out)-1] != '\n' {
				out, begin = append(out, '\n'), attrBeginJoined
			}
			out = append(out, begin...)
			for _, p := range patterns {
				out = append(out, p+" merge="+gitx.DefaultDriver+"\n"...)
			}
			return append(out, attrEnd...), false, nil
		}
		if !exists || bytes.Equal(out, old) {
			return old, false, nil
		}
		return out, len(out) == 0, nil
	})
	return err
}

// cutBlock returns data without install's block.
func cutBlock(data []byte) ([]byte, error) {
	for _, begin := range []string{attrBegin, attrBeginJoined} {
		i := bytes.Index(data, []byte(begin))
		if i < 0 {
			continue
		}
		n := bytes.Index(data[i:], []byte(attrEnd))
		if n < 0 {
			return nil, errors.New("info/attributes holds the start of enodia's block but not its end; fix it by hand")
		}
		head := data[:i]
		if begin == attrBeginJoined {
			head = bytes.TrimSuffix(head, []byte("\n"))
		}
		return append(bytes.Clone(head), data[i+n+len(attrEnd):]...), nil
	}
	return bytes.Clone(data), nil
}

func hasAttributes(commonDir string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(commonDir, "info", "attributes"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return bytes.Contains(data, []byte(attrEnd)), err
}

// checkMergeDriver is doctor's part: nothing to say unless it is installed.
func (c *cli) checkMergeDriver(ctx context.Context, r *report, commonDir string) {
	command, err := c.gitConfig(ctx, "merge.enodia.driver")
	if err != nil || command == "" {
		if had, _ := hasAttributes(commonDir); had {
			r.fail("info/attributes names the merge driver, but merge.enodia.driver is not set; run enodia install merge-driver again")
		}
		return
	}
	exe, ok := mergedriver.Installed(command)
	if !ok {
		r.fail("merge.enodia.driver is not the line install writes; run enodia install merge-driver again")
		return
	}
	if info, err := os.Stat(exe); err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		r.fail("the merge driver's binary %s is missing, so merges use git alone; run enodia install merge-driver again", exe)
		return
	}
	if v, err := c.git.Version(ctx); err == nil && !v.AtLeast(minMergeGit) {
		r.fail("git %s is too old for the merge driver; need %s or newer", v, minMergeGit)
		return
	}
	def, err := c.gitConfig(ctx, "merge.default")
	had, herr := hasAttributes(commonDir)
	switch {
	case err != nil || herr != nil:
		r.fail("%v", errors.Join(err, herr))
	case def == gitx.DefaultDriver:
		r.ok("merge driver installed for every file with no merge attribute of its own")
	case had:
		r.ok("merge driver installed for the patterns in info/attributes")
	default:
		r.warn("the merge driver is registered but no file uses it; run enodia install merge-driver again")
	}
}
