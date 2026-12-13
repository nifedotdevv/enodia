package watcher

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestParseWorktreeList(t *testing.T) {
	// Fields end in NUL; records end in an extra NUL.
	rec := func(fields ...string) string { return strings.Join(fields, "\x00") + "\x00\x00" }
	tests := []struct {
		name    string
		in      string
		want    []Worktree
		wantErr bool
	}{
		{name: "empty", in: "", want: nil},
		{
			name: "main and linked",
			in: rec("worktree /r", "HEAD aaa", "branch refs/heads/main") +
				rec("worktree /wt/a", "HEAD bbb", "branch refs/heads/feat/payments"),
			want: []Worktree{
				{Path: "/r", Head: "aaa", Branch: "refs/heads/main"},
				{Path: "/wt/a", Head: "bbb", Branch: "refs/heads/feat/payments"},
			},
		},
		{
			name: "detached, locked with reason, prunable",
			in: rec("worktree /wt/d", "HEAD ccc", "detached", "locked on a USB drive") +
				rec("worktree /wt/gone", "HEAD ddd", "branch refs/heads/old", "prunable gitdir file points to non-existent location"),
			want: []Worktree{
				{Path: "/wt/d", Head: "ccc", Detached: true, Locked: true, LockReason: "on a USB drive"},
				{Path: "/wt/gone", Head: "ddd", Branch: "refs/heads/old", Prunable: true, PruneReason: "gitdir file points to non-existent location"},
			},
		},
		{
			name: "bare, locked without reason, unknown attribute",
			in:   rec("worktree /bare.git", "bare") + rec("worktree /wt/x", "HEAD eee", "branch refs/heads/x", "locked", "future-flag yes"),
			want: []Worktree{
				{Path: "/bare.git", Bare: true},
				{Path: "/wt/x", Head: "eee", Branch: "refs/heads/x", Locked: true},
			},
		},
		{
			name: "path with spaces and no trailing NUL",
			in:   "worktree /my repo/wt\x00HEAD fff\x00branch refs/heads/a b",
			want: []Worktree{{Path: "/my repo/wt", Head: "fff", Branch: "refs/heads/a b"}},
		},
		{name: "attribute before worktree", in: "HEAD aaa\x00\x00", wantErr: true},
		{name: "empty path", in: "worktree \x00\x00", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseWorktreeList([]byte(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestNameAgents(t *testing.T) {
	tests := []struct {
		name  string
		wts   []Worktree
		names []string
	}{
		{"branch names", []Worktree{
			{Path: "/r", Branch: "refs/heads/main"},
			{Path: "/wt/a", Branch: "refs/heads/feat/payments"},
		}, []string{"main", "feat/payments"}},
		{"detached uses the folder name", []Worktree{
			{Path: "/wt/scratch/", Detached: true},
		}, []string{"scratch"}},
		{"non-branch ref kept whole", []Worktree{
			{Path: "/wt/odd", Branch: "refs/remotes/x"},
		}, []string{"refs/remotes/x"}},
		{"same folder name: enough path to tell apart", []Worktree{
			{Path: "/tmp/one/scratch", Detached: true},
			{Path: "/tmp/two/scratch", Detached: true},
			{Path: "/wt/feat", Branch: "refs/heads/feat/a"},
		}, []string{"scratch (one/scratch)", "scratch (two/scratch)", "feat/a"}},
		{"branch name collides with a folder name", []Worktree{
			{Path: "/wt/agent-a", Branch: "refs/heads/fix"},
			{Path: "/wt/fix", Detached: true},
		}, []string{"fix (agent-a)", "fix (fix)"}},
		{"deep common suffix", []Worktree{
			{Path: "/a/x/y/scratch", Detached: true},
			{Path: "/b/x/y/scratch", Detached: true},
		}, []string{"scratch (a/x/y/scratch)", "scratch (b/x/y/scratch)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agents := NameAgents(tt.wts)
			var names []string
			for i, a := range agents {
				names = append(names, a.Name)
				if a.ID != filepath.Clean(tt.wts[i].Path) {
					t.Errorf("[%d] ID = %q, want the cleaned path", i, a.ID)
				}
			}
			if !reflect.DeepEqual(names, tt.names) {
				t.Fatalf("names = %q, want %q", names, tt.names)
			}
		})
	}
}

// TestSameFolderNameAgents uses real worktrees: two detached worktrees in
// folders both called "scratch" get distinct IDs and display names.
func TestSameFolderNameAgents(t *testing.T) {
	r := gittest.NewRepo(t)
	one := r.AddWorktree("one/scratch", "tmp-1")
	two := r.AddWorktree("two/scratch", "tmp-2")
	r.Run(one, "checkout", "-q", "--detach")
	r.Run(two, "checkout", "-q", "--detach")

	wts, err := DiscoverWorktrees(context.Background(), r.Git(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	agents := Agents(wts, Config{})
	if len(agents) != 2 {
		t.Fatalf("got %d agents, want 2: %+v", len(agents), agents)
	}
	if agents[0].ID == agents[1].ID {
		t.Fatalf("agents share an ID: %q", agents[0].ID)
	}
	for i, dir := range []string{one, two} {
		if !samePath(t, agents[i].ID, dir) {
			t.Errorf("[%d] ID = %q, want %q", i, agents[i].ID, dir)
		}
	}
	if want := []string{"scratch (one/scratch)", "scratch (two/scratch)"}; agents[0].Name != want[0] || agents[1].Name != want[1] {
		t.Errorf("names = %q, %q, want %q", agents[0].Name, agents[1].Name, want)
	}
}

func TestDiscoverWorktrees(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/payments")
	b := r.AddWorktree("agent-b", "feat/billing-ui")
	d := r.AddWorktree("scratch", "tmp-branch")
	r.Run(d, "checkout", "-q", "--detach")
	r.Run(r.Dir, "worktree", "lock", "--reason", "testing", b)

	// Discovery works from any worktree; try a linked one.
	wts, err := DiscoverWorktrees(context.Background(), r.Git(), a)
	if err != nil {
		t.Fatal(err)
	}
	head := r.Run(r.Dir, "rev-parse", "HEAD")
	want := []struct {
		path, name string
		detached   bool
		locked     bool
	}{
		{r.Dir, "main", false, false},
		{a, "feat/payments", false, false},
		{b, "feat/billing-ui", false, true},
		{d, "scratch", true, false},
	}
	if len(wts) != len(want) {
		t.Fatalf("got %d worktrees, want %d: %+v", len(wts), len(want), wts)
	}
	for i, w := range want {
		got := wts[i]
		if !samePath(t, got.Path, w.path) {
			t.Errorf("[%d] path = %q, want %q", i, got.Path, w.path)
		}
		if got.shortName() != w.name || got.Detached != w.detached || got.Locked != w.locked {
			t.Errorf("[%d] = %+v (name %q), want name %q detached=%v locked=%v",
				i, got, got.shortName(), w.name, w.detached, w.locked)
		}
		if got.Head != head {
			t.Errorf("[%d] HEAD = %q, want %q", i, got.Head, head)
		}
		if !got.IsAgent() {
			t.Errorf("[%d] IsAgent = false", i)
		}
	}
	if wts[2].LockReason != "testing" {
		t.Errorf("lock reason = %q, want %q", wts[2].LockReason, "testing")
	}

	var agents []string
	for _, ag := range Agents(wts, Config{}) {
		agents = append(agents, ag.Name)
	}
	if want := []string{"feat/payments", "feat/billing-ui", "scratch"}; !reflect.DeepEqual(agents, want) {
		t.Errorf("Agents = %q, want %q (main worktree left out)", agents, want)
	}
}

func TestDiscoverPrunable(t *testing.T) {
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")
	r.RemoveAll(a)

	wts, err := DiscoverWorktrees(context.Background(), r.Git(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(wts) != 2 || !wts[1].Prunable {
		t.Fatalf("want the deleted worktree marked prunable, got %+v", wts)
	}
	agents := Agents(wts, Config{IncludeBaseWorktree: true})
	if len(agents) != 1 || agents[0].Name != "main" {
		t.Fatalf("Agents = %+v, want only main", agents)
	}
}

func TestAgentsBaseExclusion(t *testing.T) {
	wts := []Worktree{
		{Path: "/r", Branch: "refs/heads/main"},
		{Path: "/wt/dev", Branch: "refs/heads/develop"},
		{Path: "/wt/a", Branch: "refs/heads/feat/a"},
		{Path: "/wt/main-copy", Detached: true}, // detached, even if at main's commit
		{Path: "/wt/gone", Branch: "refs/heads/old", Prunable: true},
		{Path: "/bare.git", Bare: true},
	}
	tests := []struct {
		name string
		cfg  Config
		want []string
	}{
		{"default leaves main out", Config{}, []string{"develop", "feat/a", "main-copy"}},
		{"base as full ref", Config{Base: "refs/heads/main"}, []string{"develop", "feat/a", "main-copy"}},
		{"include base worktree", Config{IncludeBaseWorktree: true}, []string{"main", "develop", "feat/a", "main-copy"}},
		{"other base", Config{Base: "develop"}, []string{"main", "feat/a", "main-copy"}},
		{"remote base matches no worktree", Config{Base: "origin/main"}, []string{"main", "develop", "feat/a", "main-copy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, a := range Agents(wts, tt.cfg) {
				got = append(got, a.Name)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Agents = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDiscoverOutsideRepo(t *testing.T) {
	env := gittest.NewEnv(t)
	if _, err := DiscoverWorktrees(context.Background(), env.Git(), t.TempDir()); err == nil {
		t.Fatal("expected an error outside a repository")
	}
}

// samePath compares paths after resolving symlinks (macOS /var → /private/var).
func samePath(t *testing.T, a, b string) bool {
	t.Helper()
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}
