package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gitx"
	"github.com/nifedotdevv/enodia/internal/hooks"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

const (
	// settingsRel is Claude Code's local settings file in a checkout:
	// never committed, and in a linked worktree read from the main
	// checkout (Claude Code 2.1.353, checked by hand; see the plan).
	settingsRel = ".claude/settings.local.json"
	// excludeLines are what install adds to .git/info/exclude when the
	// file is not ignored yet, and exactly what uninstall removes.
	excludeLines = "# enodia install claude-code: Claude Code's local settings stay out of git\n/.claude/settings.local.json\n"
	// excludeMCPLines: the same for the .mcp.json files install writes.
	excludeMCPLines = "# enodia install claude-code: Claude Code's MCP file for Enodia stays out of git\n/.mcp.json\n"
	// writeTries bounds the retries when something else (Claude Code
	// saving a permission rule) writes the file while install does.
	writeTries = 3
)

// errFileMoved: the file changed between reading and replacing it.
var errFileMoved = errors.New("the file changed while enodia was writing it")

// harnessArg checks a command's one argument: the harness.
func (c *cli) harnessArg(name string, args []string) bool {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(c.stderr, "usage: enodia %s claude-code\n", name)
		return false
	}
	if args[0] != "claude-code" {
		fmt.Fprintf(c.stderr, "enodia %s: unknown harness %q (supported: claude-code, merge-driver)\n", name, args[0])
		return false
	}
	return true
}

// layout is where Claude Code reads local settings for this repository.
type layout struct {
	repo    daemon.Repo
	wts     []watcher.Worktree // every worktree git lists
	targets []string           // checkouts whose settings.local.json Enodia's hooks go into
	bare    bool               // no main checkout: each worktree has its own file
}

// findLayout lists the worktrees and picks the settings files. Sessions
// in any worktree read the main checkout's settings.local.json, so that
// one file covers every worktree, including ones added later. A bare
// repository has no main checkout: there Claude Code reads only each
// worktree's own file. Claude Code's subagent worktrees (under
// .claude/worktrees/) belong to a session that already has the hooks.
func (c *cli) findLayout(ctx context.Context) (layout, error) {
	repo, err := daemon.FindRepo(ctx, c.git, c.dir)
	if err != nil {
		return layout{}, err
	}
	wts, err := watcher.DiscoverWorktrees(ctx, c.git, c.dir)
	if err != nil {
		return layout{}, err
	}
	if len(wts) == 0 {
		return layout{}, errors.New("git lists no worktrees")
	}
	l := layout{repo: repo, wts: wts}
	if !wts[0].Bare {
		l.targets = []string{wts[0].Path}
		return l, nil
	}
	l.bare = true
	for _, w := range wts {
		if w.IsAgent() && !isSubagentWorktree(w.Path) {
			l.targets = append(l.targets, w.Path)
		}
	}
	return l, nil
}

// mcpTargets are the checkouts whose .mcp.json registers Enodia's MCP
// server: every worktree's, since a linked worktree reads only its own,
// but not Claude Code's subagent worktrees, which read the checkout's
// they are nested in.
func (l layout) mcpTargets() []string {
	var dirs []string
	for _, w := range l.wts {
		if !w.Bare && !w.Prunable && !isSubagentWorktree(w.Path) {
			dirs = append(dirs, w.Path)
		}
	}
	return dirs
}

// isSubagentWorktree reports whether a worktree is one Claude Code made
// for a subagent with isolation: worktree.
func isSubagentWorktree(path string) bool {
	return strings.Contains(filepath.ToSlash(path), "/.claude/worktrees/")
}

func (c *cli) install(args []string) int {
	if len(args) > 0 && args[0] == "merge-driver" {
		return c.installMergeDriver(args[1:])
	}
	if !c.harnessArg("install", args) {
		return 2
	}
	ctx := context.Background()
	l, err := c.findLayout(ctx)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia install: %v\n", err)
		return 1
	}
	exe, err := c.executable()
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia install: finding the enodia binary: %v\n", err)
		return 1
	}
	// A committed settings file would make Enodia's hooks a change to
	// commit, in every clone: refuse before writing anything.
	for _, dir := range l.targets {
		if tracked, err := c.isTracked(ctx, dir, settingsRel); err != nil {
			fmt.Fprintf(c.stderr, "enodia install: %v\n", err)
			return 1
		} else if tracked {
			fmt.Fprintf(c.stderr, "enodia install: %s is committed to git, so the hooks would become a change to commit.\n"+
				"Take it out of git first (git rm --cached %s), then install again.\n", filepath.Join(dir, settingsRel), settingsRel)
			return 1
		}
	}

	for _, dir := range l.targets {
		path := filepath.Join(dir, settingsRel)
		changed, err := updateFile(path, func(old []byte, _ bool) ([]byte, bool, error) {
			out, err := hooks.InstallSettings(old, exe)
			return out, false, err
		})
		if err != nil {
			fmt.Fprintf(c.stderr, "enodia install: %s: %v\nNothing was changed in it.\n", path, err)
			return 1
		}
		if changed {
			fmt.Fprintf(c.stdout, "enodia: installed Claude Code hooks in %s\n", path)
		} else {
			fmt.Fprintf(c.stdout, "enodia: Claude Code hooks already installed in %s\n", path)
		}
	}
	var events []string
	for _, e := range hooks.Entries {
		if e.Matcher != "" {
			events = append(events, fmt.Sprintf("%s (%s)", e.Event, e.Matcher))
		} else {
			events = append(events, e.Event)
		}
	}
	fmt.Fprintf(c.stdout, "  hooks:    %s\n  run:      %s %s\n", strings.Join(events, ", "), exe, strings.Join(hooks.HookArgs, " "))
	if l.bare {
		fmt.Fprintf(c.stdout, "  coverage: this repository has no main checkout, so each worktree has its own file (%d).\n"+
			"            After adding a worktree, run enodia install claude-code again.\n", len(l.targets))
	} else {
		fmt.Fprintln(c.stdout, "  coverage: sessions in every worktree of this repository read this file, including worktrees added later")
	}

	added, err := c.keepIgnored(ctx, l.repo.CommonDir, l.targets, settingsRel, excludeLines)
	switch {
	case err != nil:
		fmt.Fprintf(c.stderr, "enodia install: %v\n", err)
		return 1
	case added != "":
		fmt.Fprintf(c.stdout, "  git:      added %s to %s, so git ignores it\n", strings.TrimSpace(strings.Split(excludeLines, "\n")[1]), added)
	}
	mcpOK := c.installMCP(ctx, l, exe)
	if isTemporary(exe) {
		fmt.Fprintf(c.stdout, "warning: %s looks like a temporary build; the hooks stop working when it is removed.\n"+
			"Build enodia (make build, or go install) and run install again from that binary.\n", exe)
	}
	if _, paths, err := c.paths(l.repo); err == nil {
		if _, ok := ping(paths); !ok {
			fmt.Fprintln(c.stdout, "Start the daemon with enodia up; until then the hooks do nothing.")
		}
	}
	if !mcpOK {
		return 1
	}
	return 0
}

// installMCP registers Enodia's MCP server in every worktree's .mcp.json
// and keeps the files out of git. A committed .mcp.json is left alone:
// Enodia's entry would become a change to commit. It reports false if a
// file could not be written.
func (c *cli) installMCP(ctx context.Context, l layout, exe string) bool {
	var wrote []string
	ok := true
	for _, dir := range l.mcpTargets() {
		path := filepath.Join(dir, hooks.MCPFile)
		if tracked, err := c.isTracked(ctx, dir, hooks.MCPFile); err != nil {
			fmt.Fprintf(c.stderr, "enodia install: %v\n", err)
			ok = false
			continue
		} else if tracked {
			fmt.Fprintf(c.stdout, "  mcp:      %s is committed to git, so Enodia's MCP server was not added to it; to use the tools "+
				"in that worktree, add to its \"mcpServers\": \"enodia\": {\"type\": \"stdio\", \"command\": %q, \"args\": [\"mcp\"]}\n", path, exe)
			continue
		}
		if _, err := updateFile(path, func(old []byte, _ bool) ([]byte, bool, error) {
			out, err := hooks.InstallMCP(old, exe)
			return out, false, err
		}); err != nil {
			fmt.Fprintf(c.stderr, "enodia install: %s: %v\nNothing was changed in it; the hooks are installed, the MCP tools are not.\n", path, err)
			ok = false
			continue
		}
		wrote = append(wrote, dir)
	}
	if len(wrote) > 0 {
		fmt.Fprintf(c.stdout, "  mcp:      Enodia's MCP server (%s %s; tools claim, who_owns, peers, report_done) in %s of %d %s.\n"+
			"            A worktree added later needs enodia install claude-code again. Interactive sessions ask once to approve it.\n",
			exe, strings.Join(hooks.MCPArgs, " "), hooks.MCPFile, len(wrote), plural(int64(len(wrote)), "worktree", "worktrees"))
	}
	added, err := c.keepIgnored(ctx, l.repo.CommonDir, wrote, hooks.MCPFile, excludeMCPLines)
	switch {
	case err != nil:
		fmt.Fprintf(c.stderr, "enodia install: %v\n", err)
		return false
	case added != "":
		fmt.Fprintf(c.stdout, "  git:      added /%s to %s, so git ignores it\n", hooks.MCPFile, added)
	}
	return ok
}

func (c *cli) uninstall(args []string) int {
	if len(args) == 1 && args[0] == "merge-driver" {
		return c.uninstallMergeDriver()
	}
	if !c.harnessArg("uninstall", args) {
		return 2
	}
	ctx := context.Background()
	l, err := c.findLayout(ctx)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia uninstall: %v\n", err)
		return 1
	}
	exe, _ := c.executable()
	// Every checkout's file, not only the targets: the layout may have
	// changed since install.
	var dirs []string
	for _, w := range l.wts {
		if !w.Bare && !w.Prunable && !slices.Contains(dirs, w.Path) {
			dirs = append(dirs, w.Path)
		}
	}
	removedAny := false
	for _, dir := range dirs {
		path := filepath.Join(dir, settingsRel)
		var n int
		changed, err := updateFile(path, func(old []byte, exists bool) ([]byte, bool, error) {
			if !exists {
				return nil, false, nil
			}
			out, removed, err := hooks.UninstallSettings(old, exe)
			n = removed
			return out, removed > 0 && hooks.IsEmptyObject(out), err
		})
		if err != nil {
			fmt.Fprintf(c.stderr, "enodia uninstall: %s: %v\nNothing was changed in it.\n", path, err)
			return 1
		}
		if changed {
			removedAny = true
			fmt.Fprintf(c.stdout, "enodia: removed %d Claude Code %s from %s\n", n, plural(int64(n), "hook", "hooks"), path)
		}
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, hooks.MCPFile)
		if tracked, err := c.isTracked(ctx, dir, hooks.MCPFile); err != nil || tracked {
			continue // install never writes a committed one
		}
		changed, err := updateFile(path, func(old []byte, exists bool) ([]byte, bool, error) {
			if !exists {
				return nil, false, nil
			}
			out, removed, err := hooks.UninstallMCP(old, exe)
			return out, removed && hooks.IsEmptyObject(out), err
		})
		if err != nil {
			fmt.Fprintf(c.stderr, "enodia uninstall: %s: %v\nNothing was changed in it.\n", path, err)
			return 1
		}
		if changed {
			removedAny = true
			fmt.Fprintf(c.stdout, "enodia: removed Enodia's MCP server from %s\n", path)
		}
	}
	excluded, err := removeExclude(l.repo.CommonDir)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia uninstall: %v\n", err)
		return 1
	}
	if excluded != "" {
		removedAny = true
		fmt.Fprintf(c.stdout, "enodia: removed the lines install added to %s\n", excluded)
		for _, dir := range dirs {
			if _, err := os.Stat(filepath.Join(dir, settingsRel)); err == nil {
				if ignored, err := c.isIgnored(ctx, dir, settingsRel); err == nil && !ignored {
					fmt.Fprintf(c.stdout, "  note: %s holds other settings and is no longer ignored by git, as before install\n", filepath.Join(dir, settingsRel))
				}
			}
		}
	}
	if !removedAny {
		fmt.Fprintln(c.stdout, "enodia: Claude Code hooks are not installed in this repository")
	}
	return 0
}

// updateFile reads path, asks change for the new contents, and writes
// them through a temp file and a rename, keeping the file's mode. change
// gets the old bytes and whether the file exists, and may ask to delete
// the file instead (remove). Just before the rename the file is read
// again; if something else wrote it meanwhile, it starts over. A symlink
// is followed, so its target is what changes. It reports whether
// anything changed.
func updateFile(path string, change func(old []byte, exists bool) (data []byte, remove bool, err error)) (bool, error) {
	for range writeTries {
		changed, err := updateOnce(path, change)
		if !errors.Is(err, errFileMoved) {
			return changed, err
		}
	}
	return false, fmt.Errorf("%w %d times; try again", errFileMoved, writeTries)
}

func updateOnce(path string, change func([]byte, bool) ([]byte, bool, error)) (bool, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	data, remove, err := change(old, exists)
	if err != nil {
		return false, err
	}
	if !remove && (bytes.Equal(data, old) && exists || data == nil) {
		return false, nil
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if !remove {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
	}
	var tmp string
	if !remove {
		f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".enodia-*")
		if err != nil {
			return false, err
		}
		tmp = f.Name()
		defer os.Remove(tmp) // gone after the rename; cleans up on failure
		_, err = f.Write(data)
		if err == nil {
			err = f.Chmod(mode)
		}
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return false, err
		}
	}
	now, err := os.ReadFile(path)
	if (err == nil) != exists || !bytes.Equal(now, old) {
		return false, errFileMoved
	}
	if remove {
		if err := os.Remove(path); err != nil {
			return false, err
		}
		os.Remove(filepath.Dir(path)) // the .claude folder, only if install left it empty
		return true, nil
	}
	return true, os.Rename(tmp, path)
}

// keepIgnored makes sure git ignores each target's settings file, adding
// excludeLines to the shared info/exclude (read by every worktree, never
// committed) when one is not. It returns the exclude file if it wrote it.
func (c *cli) keepIgnored(ctx context.Context, commonDir string, dirs []string, rel, lines string) (string, error) {
	exclude := filepath.Join(commonDir, "info", "exclude")
	wrote := ""
	for _, dir := range dirs {
		ignored, err := c.isIgnored(ctx, dir, rel)
		if err != nil {
			return "", err
		}
		if ignored {
			continue
		}
		if wrote == "" {
			if _, err := updateFile(exclude, func(old []byte, _ bool) ([]byte, bool, error) {
				if bytes.Contains(old, []byte(lines)) {
					return old, false, nil
				}
				if len(old) > 0 && old[len(old)-1] != '\n' {
					old = append(old, '\n')
				}
				return append(old, lines...), false, nil
			}); err != nil {
				return "", err
			}
			wrote = exclude
		}
		if ignored, err := c.isIgnored(ctx, dir, rel); err != nil {
			return "", err
		} else if !ignored {
			return "", fmt.Errorf("%s is still not ignored after adding it to %s: a .gitignore in %s may un-ignore it (!)",
				filepath.Join(dir, rel), exclude, dir)
		}
	}
	return wrote, nil
}

// removeExclude takes excludeLines out of info/exclude, and returns the
// file if it held them.
func removeExclude(commonDir string) (string, error) {
	exclude := filepath.Join(commonDir, "info", "exclude")
	changed, err := updateFile(exclude, func(old []byte, exists bool) ([]byte, bool, error) {
		if !exists {
			return nil, false, nil
		}
		out := bytes.ReplaceAll(old, []byte(excludeLines), nil)
		return bytes.ReplaceAll(out, []byte(excludeMCPLines), nil), false, nil
	})
	if err != nil || !changed {
		return "", err
	}
	return exclude, nil
}

// isIgnored asks git whether rel (in checkout dir) is ignored.
func (c *cli) isIgnored(ctx context.Context, dir, rel string) (bool, error) {
	_, err := c.git.Run(ctx, dir, "check-ignore", "-q", "--", rel)
	var ge *gitx.Error
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ge) && ge.ExitCode == 1:
		return false, nil
	}
	return false, fmt.Errorf("asking git whether %s is ignored: %w", filepath.Join(dir, rel), err)
}

// isTracked asks git whether rel (in checkout dir) is committed.
func (c *cli) isTracked(ctx context.Context, dir, rel string) (bool, error) {
	out, err := c.git.Run(ctx, dir, "ls-files", "-z", "--", rel)
	if err != nil {
		return false, fmt.Errorf("asking git whether %s is tracked: %w", filepath.Join(dir, rel), err)
	}
	return len(out) > 0, nil
}

// executable is the absolute path, symlinks resolved, the hooks run.
func (c *cli) executable() (string, error) {
	exe := c.exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return "", err
		}
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Abs(exe)
}

// isTemporary reports whether exe is a build that will disappear: go run
// builds into a go-build folder in the temp folder.
func isTemporary(exe string) bool {
	return strings.Contains(filepath.ToSlash(exe), "/go-build")
}

// paths returns the daemon's paths for a repository.
func (c *cli) paths(repo daemon.Repo) (daemon.Repo, daemon.Paths, error) {
	p, err := daemon.DefaultPaths(repo)
	return repo, p, err
}
