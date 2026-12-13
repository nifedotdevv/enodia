package watcher

import (
	"context"
	"strings"
	"testing"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

func TestLoadConfig(t *testing.T) {
	ctx := context.Background()
	r := gittest.NewRepo(t)
	a := r.AddWorktree("agent-a", "feat/a")

	cfg, err := LoadConfig(ctx, r.Git(), r.Dir)
	if err != nil || cfg != (Config{}) {
		t.Fatalf("defaults: cfg = %+v, err = %v; want zero Config", cfg, err)
	}
	if cfg.BaseBranch() != "main" {
		t.Errorf("default base = %q, want main", cfg.BaseBranch())
	}

	r.Run(r.Dir, "config", ConfigBase, "develop")
	r.Run(r.Dir, "config", ConfigIncludeBaseWorktree, "yes")
	cfg, err = LoadConfig(ctx, r.Git(), a) // read from a linked worktree: same repository config
	if err != nil || cfg != (Config{Base: "develop", IncludeBaseWorktree: true}) {
		t.Fatalf("set: cfg = %+v, err = %v", cfg, err)
	}

	r.Run(r.Dir, "config", ConfigIncludeBaseWorktree, "off")
	if cfg, err = LoadConfig(ctx, r.Git(), r.Dir); err != nil || cfg.IncludeBaseWorktree {
		t.Fatalf("off: cfg = %+v, err = %v", cfg, err)
	}

	r.Run(r.Dir, "config", ConfigIncludeBaseWorktree, "maybe")
	_, err = LoadConfig(ctx, r.Git(), r.Dir)
	if err == nil || !strings.Contains(err.Error(), "enodia.includeBaseWorktree") || !strings.Contains(err.Error(), "maybe") {
		t.Fatalf("bad boolean: err = %v, want a clear error", err)
	}
}
