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
	if cfg.BaseBranch() != "main" || cfg.EnforceMode() != EnforceOnce {
		t.Errorf("default base = %q, enforce = %q; want main and once", cfg.BaseBranch(), cfg.EnforceMode())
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

// TestLoadConfigEnforce: enodia.enforce is off, once or strict; anything
// else is an error that names the key, the value and the choices.
func TestLoadConfigEnforce(t *testing.T) {
	ctx := context.Background()
	r := gittest.NewRepo(t)
	for _, v := range []string{EnforceOff, EnforceOnce, EnforceStrict} {
		r.Run(r.Dir, "config", ConfigEnforce, v)
		cfg, err := LoadConfig(ctx, r.Git(), r.Dir)
		if err != nil || cfg.Enforce != v || cfg.EnforceMode() != v {
			t.Errorf("%s: cfg = %+v, err = %v", v, cfg, err)
		}
	}
	for _, v := range []string{"Once", "true", "block", ""} {
		r.Run(r.Dir, "config", ConfigEnforce, v)
		_, err := LoadConfig(ctx, r.Git(), r.Dir)
		if err == nil || !strings.Contains(err.Error(), "enodia.enforce") || !strings.Contains(err.Error(), "off, once or strict") {
			t.Errorf("%q: err = %v, want an error naming enodia.enforce and its values", v, err)
		}
	}
}
