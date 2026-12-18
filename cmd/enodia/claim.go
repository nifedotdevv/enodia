package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/daemon"
	"github.com/nifedotdevv/enodia/internal/gitx"
)

// initRepo checks git and creates the claims log if it is missing. It is
// safe to run again, and while a daemon runs.
func (c *cli) initRepo(args []string) int {
	if !c.flags("init", args, nil) {
		return 2
	}
	ctx := context.Background()
	v, err := c.git.Version(ctx)
	switch {
	case err != nil:
		fmt.Fprintf(c.stderr, "enodia init: could not run git: %v\n", err)
		return 1
	case !v.AtLeast(gitx.MinVersion):
		fmt.Fprintf(c.stderr, "enodia init: git %s is too old; Enodia needs %s or newer\n", v, gitx.MinVersion)
		return 1
	}
	repo, err := daemon.FindRepo(ctx, c.git, c.dir)
	if err != nil {
		fmt.Fprintln(c.stderr, "enodia: not inside a git repository")
		return 1
	}
	commit, n, created, err := claims.Log{Git: c.git, Dir: c.dir}.Init(ctx, time.Now())
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia init: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.stdout, "✓ git %s (need %s+)\n", v, gitx.MinVersion)
	fmt.Fprintf(c.stdout, "✓ repository %s\n", repo.Root)
	if created {
		fmt.Fprintf(c.stdout, "✓ claims log %s created (%s)\n", claims.Ref, shortID(commit))
	} else {
		fmt.Fprintf(c.stdout, "✓ claims log %s already there (%s, %d %s)\n", claims.Ref, shortID(commit), n, plural(int64(n), "claim", "claims"))
	}
	fmt.Fprintln(c.stdout, "Next: enodia up")
	return 0
}

// claim claims files for the agent whose worktree this is, or releases
// them. Exit 0 if every file ended up as asked, 1 if any did not.
func (c *cli) claim(args []string) int {
	release := false
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" { // everything after it is a file
			files = append(files, args[i+1:]...)
			break
		}
		switch {
		case a == "--release" || a == "-release":
			release = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(c.stderr, "enodia claim: unknown option %q\n\n%s", a, usage)
			return 2
		default:
			files = append(files, a)
		}
	}
	if len(files) == 0 {
		fmt.Fprintf(c.stderr, "enodia claim: name at least one file\n\n%s", usage)
		return 2
	}
	cwd, err := filepath.Abs(c.dir)
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	cwd = daemon.ResolvePath(cwd)
	paths := make([]string, len(files))
	for i, f := range files {
		p := f
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		paths[i] = daemon.ResolvePath(p)
		if info, err := os.Stat(paths[i]); err == nil && info.IsDir() {
			fmt.Fprintf(c.stderr, "enodia claim: %s is a folder; claims are for files\n", f)
			return 2
		}
	}

	repo, sock, ok := c.locate(context.Background())
	if !ok {
		return 1
	}
	cl, err := daemon.Dial(sock.Socket, dialTimeout)
	if errors.Is(err, daemon.ErrNotRunning) {
		fmt.Fprintf(c.stderr, "enodia is not running for %s.\nStart it with: enodia up\n", repo.Root)
		return exitNotRunning
	}
	if err != nil {
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	defer cl.Close()
	ans, err := cl.Claim(daemon.ClaimRequest{Cwd: cwd, Paths: paths, Release: release})
	var derr *daemon.Error
	switch {
	case errors.As(err, &derr) && derr.Code == daemon.CodeNotAgent:
		fmt.Fprintf(c.stderr, "enodia claim: %s is not in an agent's worktree.\nRun it in the worktree of the agent the files are for.\n", cwd)
		return 1
	case errors.As(err, &derr) && derr.Code == daemon.CodeUnknownType:
		fmt.Fprintln(c.stderr, "enodia claim: the running daemon is older than this enodia. Restart it: enodia down && enodia up")
		return 1
	case err != nil:
		fmt.Fprintf(c.stderr, "enodia: %v\n", err)
		return 1
	}
	return printClaim(c, files, ans, release)
}

// printClaim shows one line per file and returns the exit code.
func printClaim(c *cli, files []string, ans daemon.Claim, release bool) int {
	code := 0
	now := time.Now()
	tw := tabwriter.NewWriter(c.stdout, 0, 0, 2, ' ', 0)
	for i, r := range ans.Results {
		name := clean(r.File)
		if name == "" {
			name = clean(files[i])
		}
		var note string
		switch r.Result {
		case daemon.ClaimClaimed:
		case daemon.ClaimAlready:
			note = "already yours"
		case daemon.ClaimReleased:
			if r.Claim != nil {
				note = "now " + claimNote(*r.Claim, now)
			}
		case daemon.ClaimTaken:
			code = 1
			if r.Claim != nil {
				note = claimNote(*r.Claim, now)
			}
		case daemon.ClaimNotClaimed:
			code = 1
			if r.Claim != nil {
				note = claimNote(*r.Claim, now)
			} else {
				note = "nobody holds it"
			}
		case daemon.ClaimWhileChange:
			code = 1
			note = "yours while you change it; a first-change claim cannot be released"
		case daemon.ClaimOutside:
			code = 1
			note = "not a file in " + clean(ans.Agent.Name) + "'s worktree"
		default:
			code = 1
		}
		result := strings.ReplaceAll(clean(r.Result), "_", " ")
		fmt.Fprintf(tw, "%s\t%s\t%s\n", result, name, note)
	}
	tw.Flush()
	return code
}

// claimNote says who holds a file, how and since when.
func claimNote(cs daemon.ClaimStatus, now time.Time) string {
	return fmt.Sprintf("%s, %s since %s", clean(cs.Agent.Name), kindName(cs.Kind), when(cs.Since, now))
}

// kindName shows a claim's kind for people.
func kindName(kind string) string {
	switch kind {
	case daemon.ClaimFirstChange:
		return "first change"
	case daemon.ClaimExplicit:
		return "explicit"
	}
	return clean(kind)
}

func shortID(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
