package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/watcher"
)

// TestStoreClaims: claim requests, first-change claims from snapshots,
// and claims in check_edit and status, all from memory.
func TestStoreClaims(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s := newStore("/repo", "main", "v", 1, t0)
	woke := 0
	s.notify = func() { woke++ }
	a := watcher.Agent{ID: "/wt/a", Name: "feat/a", Worktree: watcher.Worktree{Path: "/wt/a", Branch: "refs/heads/feat/a"}}
	b := watcher.Agent{ID: "/wt/b", Name: "feat/b", Worktree: watcher.Worktree{Path: "/wt/b", Branch: "refs/heads/feat/b"}}
	nested := watcher.Agent{ID: "/wt/a/inner", Name: "inner", Worktree: watcher.Worktree{Path: "/wt/a/inner", Branch: "refs/heads/inner"}}
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0, Agent: a,
		Changes: []watcher.FileChange{{Kind: watcher.Renamed, Path: "new.go", OldPath: "old.go"}}})
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(time.Second), Agent: b,
		Changes: []watcher.FileChange{{Kind: watcher.Modified, Path: "new.go"}}})
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(time.Second), Agent: nested})
	s.apply(watcher.Result{Kind: watcher.ResultReady, Time: t0.Add(2 * time.Second)})
	if woke == 0 {
		t.Error("first-change claims did not wake the claims writer")
	}

	st := s.status(t0.Add(time.Minute))
	var got []string
	for _, c := range st.Claims {
		got = append(got, fmt.Sprintf("%s=%s(%s,%s)", c.File, c.Agent.Name, c.Kind, c.Branch))
	}
	if want := "[new.go=feat/a(first_change,feat/a) old.go=feat/a(first_change,feat/a)]"; fmt.Sprint(got) != want {
		t.Errorf("claims = %v, want %s (a rename claims both paths)", got, want)
	}
	if l := st.Daemon.ClaimsLog; l.Ref != claims.Ref || l.Pending != 2 || l.Commit != "" || l.Written != nil {
		t.Errorf("claims log = %+v, want 2 pending and no commit yet", l)
	}

	ans, cerr := s.claim(ClaimRequest{Cwd: "/wt/b/sub", Paths: []string{
		"/wt/b/notes.md",       // free
		"/wt/b/new.go",         // A's
		"/wt/a/x.go",           // in A's worktree
		"/wt/b",                // the worktree itself
		"/wt/b/.git/config",    // git's own files
		"/elsewhere/x",         // outside every worktree
		"/repo/README.md",      // the main checkout, not B's
		"/wt/b/sub/deep/n.txt", // a file that does not exist yet
	}}, t0.Add(3*time.Second))
	if cerr != nil {
		t.Fatal(cerr)
	}
	if ans.Agent.ID != b.ID || len(ans.Results) != 8 {
		t.Fatalf("answer = %+v", ans)
	}
	want := []string{"claimed", "taken", "outside", "outside", "outside", "outside", "outside", "claimed"}
	for i, r := range ans.Results {
		if r.Result != want[i] {
			t.Errorf("%s: %s, want %s", r.Path, r.Result, want[i])
		}
	}
	if r := ans.Results[1]; r.File != "new.go" || r.Claim == nil || r.Claim.Agent.Name != "feat/a" || r.Claim.Kind != ClaimFirstChange {
		t.Errorf("taken result = %+v, want A's first-change claim", r)
	}
	if r := ans.Results[7]; r.File != "sub/deep/n.txt" || r.Claim == nil || r.Claim.Kind != ClaimExplicit || !r.Claim.Since.Equal(t0.Add(3*time.Second)) {
		t.Errorf("new file result = %+v", r)
	}

	// The innermost worktree is the caller.
	ans, _ = s.claim(ClaimRequest{Cwd: "/wt/a/inner", Paths: []string{"/wt/a/inner/i.go", "/wt/a/a.go"}}, t0)
	if ans.Agent.ID != nested.ID || ans.Results[0].Result != ClaimClaimed || ans.Results[1].Result != ClaimOutside {
		t.Errorf("nested worktree claim = %+v", ans)
	}

	// Releases.
	ans, _ = s.claim(ClaimRequest{Cwd: "/wt/b", Release: true, Paths: []string{"/wt/b/notes.md", "/wt/b/new.go", "/wt/b/notes.md"}}, t0)
	if r := ans.Results; r[0].Result != ClaimReleased || r[0].Claim != nil || r[1].Result != ClaimNotClaimed || r[2].Result != ClaimNotClaimed {
		t.Errorf("release = %+v", r)
	}
	ans, _ = s.claim(ClaimRequest{Cwd: "/wt/a", Release: true, Paths: []string{"/wt/a/new.go"}}, t0)
	if r := ans.Results[0]; r.Result != ClaimWhileChange {
		t.Errorf("releasing a first-change claim = %+v", r)
	}

	// Not an agent.
	if _, cerr := s.claim(ClaimRequest{Cwd: "/repo", Paths: []string{"/repo/x"}}, t0); cerr == nil || cerr.Code != CodeNotAgent {
		t.Errorf("claim from the main checkout = %v, want %s", cerr, CodeNotAgent)
	}

	// check_edit carries the file's claim, whoever asks.
	ce, _ := s.checkEdit(CheckEditRequest{Cwd: "/wt/b", Path: "/wt/b/new.go"}, t0)
	if ce.Claim == nil || ce.Claim.Agent.ID != a.ID || ce.Claim.File != "new.go" {
		t.Errorf("check_edit claim = %+v", ce.Claim)
	}
	if ce, _ := s.checkEdit(CheckEditRequest{Cwd: "/wt/b", Path: "/wt/b/free.go"}, t0); ce.Claim != nil {
		t.Errorf("check_edit on an unclaimed file has a claim: %+v", ce.Claim)
	}

	// A renamed agent shows its current name; its claim keeps the branch
	// it was made on.
	a.Name = "renamed"
	s.apply(watcher.Result{Kind: watcher.ResultUpdated, Time: t0.Add(time.Minute), Agent: a,
		Changes: []watcher.FileChange{{Kind: watcher.Renamed, Path: "new.go", OldPath: "old.go"}}})
	for _, c := range s.status(t0).Claims {
		if c.Agent.ID == a.ID && (c.Agent.Name != "renamed" || c.Branch != "feat/a") {
			t.Errorf("claim of a renamed agent = %+v", c)
		}
	}

	// Removing A passes new.go to B, which still changes it.
	s.apply(watcher.Result{Kind: watcher.ResultRemoved, Time: t0.Add(2 * time.Minute), Agent: a})
	if c, ok := s.claims.On("new.go"); !ok || c.Agent.ID != b.ID || c.Kind != claims.FirstChange {
		t.Errorf("new.go after A is removed = %+v, %v; want B's", c, ok)
	}
}

// readLog returns the claims log's commit and claims, by agent name and
// kind, as "file=name(kind)".
func readLog(t *testing.T, r *gittest.Repo) (string, []string) {
	t.Helper()
	commit, cs, err := claims.Log{Git: r.Git(), Dir: r.Dir}.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, fmt.Sprintf("%s=%s(%s)", c.Path, c.Agent.Name, c.Kind))
	}
	return commit, out
}

func claimList(st Status) []string {
	var out []string
	for _, c := range st.Claims {
		out = append(out, fmt.Sprintf("%s=%s(%s)", c.File, c.Agent.Name, c.Kind))
	}
	return out
}

func mustClaim(t *testing.T, c *Client, req ClaimRequest) Claim {
	t.Helper()
	ans, err := c.Claim(req)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// TestClaimsSurviveRestart: first-change and explicit claims are in the
// log when the daemon stops, and the next daemon starts from them: the
// first agent keeps the file even when the other agent's snapshot comes
// first, and the explicit claim on a file nobody changes (which only the
// log knows about) is back. A restart that changes nothing writes
// nothing.
func TestClaimsSurviveRestart(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	paths := testPaths(t)
	d := startDaemon(t, r, paths, nil)

	r.Write(a, "shared.go", lines12(map[int]string{2: "A"}))
	d.waitStatus(5*time.Second, "A's first-change claim", func(st Status) bool { return len(st.Claims) == 1 })
	r.Write(b, "shared.go", lines12(map[int]string{11: "B"}))
	st := d.waitStatus(5*time.Second, "the overlap", func(st Status) bool { return len(st.Overlaps) == 1 })
	since := st.Claims[0].Since
	mustClaim(t, d.client(), ClaimRequest{Cwd: b, Paths: []string{filepath.Join(b, "docs", "plan.md")}})
	st = d.waitStatus(5*time.Second, "both claims written", func(st Status) bool {
		return len(st.Claims) == 2 && st.Daemon.ClaimsLog.Pending == 0 && st.Daemon.ClaimsLog.Commit != ""
	})
	want := "[docs/plan.md=feat/b(explicit) shared.go=feat/a(first_change)]"
	if got := fmt.Sprint(claimList(st)); got != want {
		t.Fatalf("claims = %s, want %s", got, want)
	}
	if err := d.stop(); err != nil {
		t.Fatal(err)
	}
	commit, logged := readLog(t, r)
	if fmt.Sprint(logged) != want {
		t.Fatalf("log after stop = %v, want %s", logged, want)
	}

	d = startDaemon(t, r, paths, nil)
	st = d.waitStatus(5*time.Second, "claims back", func(st Status) bool { return st.Ready && len(st.Claims) == 2 })
	if got := fmt.Sprint(claimList(st)); got != want {
		t.Errorf("claims after restart = %s, want %s", got, want)
	}
	if !st.Claims[1].Since.Equal(since) {
		t.Errorf("shared.go claimed since %v after restart, want %v", st.Claims[1].Since, since)
	}
	if st.Daemon.ClaimsLog.Commit != commit {
		t.Errorf("claims log commit = %s, want %s", st.Daemon.ClaimsLog.Commit, commit)
	}
	if !strings.Contains(d.logs.String(), "claims: read 2 from refs/enodia/claims") {
		t.Errorf("log should say the claims were read:\n%s", d.logs)
	}
	if err := d.stop(); err != nil {
		t.Fatal(err)
	}
	if again, _ := readLog(t, r); again != commit {
		t.Errorf("a restart that changed nothing moved the log from %s to %s", commit, again)
	}
}

// TestClaimsBurstIsOneCommit: ten claim requests in quick succession end
// up in one commit, about a second after the first.
func TestClaimsBurstIsOneCommit(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	d := startDaemon(t, r, testPaths(t), nil)
	c := d.client()
	start := time.Now()
	for i := range 10 {
		mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, fmt.Sprintf("f%d.go", i))}})
	}
	sent := time.Since(start)
	st := d.waitStatus(5*time.Second, "the burst written", func(st Status) bool {
		return st.Daemon.ClaimsLog.Pending == 0 && st.Daemon.ClaimsLog.Commit != ""
	})
	written := st.Daemon.ClaimsLog.Written.Sub(start)
	t.Logf("10 claim requests sent in %s; one commit written %s after the first", sent.Round(time.Microsecond), written.Round(time.Millisecond))
	if n := r.Run(r.Dir, "rev-list", "--count", claims.Ref); n != "1" {
		t.Errorf("the burst made %s commits, want 1", n)
	}
	if events := r.Run(r.Dir, "cat-file", "blob", claims.Ref+":events.jsonl"); strings.Count(events, "\n") != 9 {
		t.Errorf("events.jsonl has %d lines, want 10:\n%s", strings.Count(events, "\n")+1, events)
	}
	if len(st.Claims) != 10 {
		t.Errorf("%d claims, want 10", len(st.Claims))
	}
	if written < 900*time.Millisecond {
		t.Errorf("written %s after the first claim: the daemon should gather changes for a second", written)
	}
}

// TestClaimsRefMovedElsewhere: something else moves the claims ref. The
// daemon's next write fails instead of overwriting it, then reads the
// log again and lands its events on top: the other commit stays in the
// chain, and its claim stays live.
func TestClaimsRefMovedElsewhere(t *testing.T) {
	gittest.Slow(t)
	r := daemonRepo(t)
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	d := startDaemon(t, r, testPaths(t), func(o *Options) { o.claimsDelay = 50 * time.Millisecond })
	c := d.client()
	mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, "x.go")}})
	st := d.waitStatus(5*time.Second, "x.go written", func(st Status) bool { return st.Daemon.ClaimsLog.Commit != "" && st.Daemon.ClaimsLog.Pending == 0 })
	ours := st.Daemon.ClaimsLog.Commit

	// Another writer appends a commit giving y.go to agent B.
	log := claims.Log{Git: r.Git(), Dir: r.Dir}
	_, cs, err := log.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cs = append(cs, claims.Claim{Path: "y.go", Agent: claims.Agent{ID: realPath(t, b), Name: "feat/b", Branch: "feat/b"}, Kind: claims.Explicit, Since: time.Now()})
	theirs, err := log.Write(context.Background(), ours, cs, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, "z.go")}})
	st = d.waitStatus(5*time.Second, "z.go written on top", func(st Status) bool {
		return st.Daemon.ClaimsLog.Pending == 0 && st.Daemon.ClaimsLog.Commit != theirs && st.Daemon.ClaimsLog.Commit != ours
	})
	if parent := r.Run(r.Dir, "rev-parse", claims.Ref+"^"); parent != theirs {
		t.Errorf("the daemon's commit has parent %s, want the other writer's %s", parent, theirs)
	}
	want := "[x.go=feat/a(explicit) y.go=feat/b(explicit) z.go=feat/a(explicit)]"
	if _, logged := readLog(t, r); fmt.Sprint(logged) != want {
		t.Errorf("log = %v, want %s", logged, want)
	}
	if got := fmt.Sprint(claimList(st)); got != want {
		t.Errorf("status claims = %s, want %s", got, want)
	}
	if !strings.Contains(d.logs.String(), "was moved by something else") {
		t.Errorf("log should say the ref moved:\n%s", d.logs)
	}
}

// TestClaimsWriteNothingElse: every file of the repository and its
// worktrees, git's own files included, is the same after two daemon runs
// that take snapshots, run merge checks and write claims, except git's
// objects and refs/enodia/claims. The repository logs every ref update
// and has hooks that record any run, so a reflog or a hook would show.
func TestClaimsWriteNothingElse(t *testing.T) { testWritesNothingElse(t, false) }

// The same with the merge driver installed: a check must not run it, or
// merge-tree would leave its temp files in a worktree.
func TestClaimsWriteNothingElseWithMergeDriver(t *testing.T) { testWritesNothingElse(t, true) }

func testWritesNothingElse(t *testing.T, driver bool) {
	gittest.Slow(t)
	r := daemonRepo(t)
	if driver {
		r.Run(r.Dir, "config", "merge.default", "enodia")
		r.Run(r.Dir, "config", "merge.enodia.driver", "echo ran >> \"$(git rev-parse --git-common-dir)/hook-ran\"")
	}
	a, b := r.AddWorktree("agent-a", "feat/a"), r.AddWorktree("agent-b", "feat/b")
	r.Run(r.Dir, "config", "core.logAllRefUpdates", "always")
	for _, hook := range []string{"reference-transaction", "post-index-change", "pre-commit", "post-commit", "post-checkout", "pre-push"} {
		script := "#!/bin/sh\necho " + hook + " >> \"$(git rev-parse --git-common-dir)/hook-ran\"\n"
		if err := os.WriteFile(filepath.Join(r.Dir, ".git", "hooks", hook), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.Write(a, "shared.go", lines12(map[int]string{3: "A"}))
	r.Write(a, "a.go", "package a\n")
	r.Write(b, "shared.go", lines12(map[int]string{3: "B"}))
	r.Write(b, "b.go", "package b\n")
	r.Run(b, "add", "b.go") // staged in B's real index
	r.Write(r.Dir, "main-only.txt", "untracked in the main checkout\n")
	roots := []string{r.Dir, a, b}
	before := fileState(t, roots)

	paths := testPaths(t)
	for run := range 2 {
		d := startDaemon(t, r, paths, func(o *Options) { o.claimsDelay = 50 * time.Millisecond })
		d.waitStatus(5*time.Second, "the conflict", func(st Status) bool { return len(st.Conflicts) == 1 })
		c := d.client()
		mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, fmt.Sprintf("run%d.md", run))}})
		mustClaim(t, c, ClaimRequest{Cwd: b, Paths: []string{filepath.Join(b, "b.go"), filepath.Join(b, "later.go")}})
		mustClaim(t, c, ClaimRequest{Cwd: b, Release: true, Paths: []string{filepath.Join(b, "later.go")}})
		d.waitStatus(5*time.Second, "claims written", func(st Status) bool { return st.Daemon.ClaimsLog.Pending == 0 })
		mustClaim(t, c, ClaimRequest{Cwd: a, Paths: []string{filepath.Join(a, "at-stop.md")}}) // written at shutdown
		if err := d.stop(); err != nil {
			t.Fatal(err)
		}
	}

	after := fileState(t, roots)
	if diff := diffState(before, after); diff != "" {
		t.Errorf("files changed outside git's objects and refs/enodia/:\n%s", diff)
	}
	enodiaRefs, err := os.ReadDir(filepath.Join(r.Dir, ".git", "refs", "enodia"))
	if err != nil || len(enodiaRefs) != 1 || enodiaRefs[0].Name() != "claims" {
		t.Errorf("refs/enodia/ holds %v (%v), want only claims", enodiaRefs, err)
	}
	_, logged := readLog(t, r)
	want := "[a.go=feat/a(first_change) at-stop.md=feat/a(explicit) b.go=feat/b(explicit) run0.md=feat/a(explicit) run1.md=feat/a(explicit) shared.go=feat/a(first_change)]"
	if got := fmt.Sprint(logged); got != want && got != strings.Replace(want, "shared.go=feat/a", "shared.go=feat/b", 1) {
		t.Errorf("log = %s, want %s (shared.go may be either agent's: they changed it before the first snapshot)", got, want)
	}
}

// fileState records every file and folder under roots: each file's mode,
// size, modification time and content hash. Git's objects and
// refs/enodia/ are left out: Enodia writes there.
func fileState(t *testing.T, roots []string) map[string]string {
	t.Helper()
	state := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() && (rel == ".git/objects" || rel == ".git/refs/enodia") {
				return filepath.SkipDir
			}
			key := filepath.Base(root) + "/" + rel
			info, err := d.Info()
			if err != nil {
				return err
			}
			if d.IsDir() {
				state[key] = "dir"
				return nil
			}
			var sum string
			if info.Mode().IsRegular() {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				h := sha256.Sum256(data)
				sum = hex.EncodeToString(h[:8])
			}
			state[key] = fmt.Sprintf("%v %d %d %s", info.Mode(), info.Size(), info.ModTime().UnixNano(), sum)
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return state
}

func diffState(before, after map[string]string) string {
	var lines []string
	for k, v := range before {
		if w, ok := after[k]; !ok {
			lines = append(lines, "removed "+k)
		} else if w != v {
			lines = append(lines, fmt.Sprintf("changed %s: %s -> %s", k, v, w))
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			lines = append(lines, "added "+k)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}
