package watcher

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Git config keys Enodia reads. Set them with, for example,
// `git config enodia.base develop`.
const (
	ConfigBase                = "enodia.base"                // the branch agents branch from; default main
	ConfigIncludeBaseWorktree = "enodia.includeBaseWorktree" // count a worktree on the base branch as an agent; default false
	ConfigEnforce             = "enodia.enforce"             // off, once or strict; default once
)

// Values of enodia.enforce: what a hook does when an agent edits a file
// with a confirmed conflict.
const (
	EnforceOff    = "off"    // never block: warn instead
	EnforceOnce   = "once"   // block the first edit the agent hasn't been told about; the retry goes through
	EnforceStrict = "strict" // block every edit of the file while the conflict lasts
)

// LoadConfig reads Enodia's settings from the git config of the repository
// containing dir. Unset keys keep their defaults; a value git cannot parse,
// such as a non-boolean enodia.includeBaseWorktree, or an enodia.enforce
// other than off, once or strict, is an error.
func LoadConfig(ctx context.Context, g *gitx.Git, dir string) (Config, error) {
	var cfg Config
	base, ok, err := configValue(ctx, g, dir, ConfigBase)
	if err != nil {
		return Config{}, err
	}
	if ok {
		cfg.Base = base
	}
	include, ok, err := configValue(ctx, g, dir, ConfigIncludeBaseWorktree, "--type=bool")
	if err != nil {
		return Config{}, err
	}
	cfg.IncludeBaseWorktree = ok && include == "true"
	enforce, ok, err := configValue(ctx, g, dir, ConfigEnforce)
	if err != nil {
		return Config{}, err
	}
	if ok {
		switch enforce {
		case EnforceOff, EnforceOnce, EnforceStrict:
			cfg.Enforce = enforce
		default:
			return Config{}, fmt.Errorf("git config %s is %q: use %s, %s or %s", ConfigEnforce, enforce, EnforceOff, EnforceOnce, EnforceStrict)
		}
	}
	return cfg, nil
}

// configValue returns a key's value and whether it is set.
func configValue(ctx context.Context, g *gitx.Git, dir, key string, flags ...string) (string, bool, error) {
	args := append(append([]string{"config"}, flags...), "--get", key)
	out, err := g.Run(ctx, dir, args...)
	var gerr *gitx.Error
	switch {
	case err == nil:
		return strings.TrimSpace(string(out)), true, nil
	case errors.As(err, &gerr) && gerr.ExitCode == 1:
		return "", false, nil // not set
	case errors.As(err, &gerr) && strings.TrimSpace(gerr.Stderr) != "":
		return "", false, fmt.Errorf("reading git config %s: %s", key, strings.TrimSpace(gerr.Stderr))
	default:
		return "", false, fmt.Errorf("reading git config %s: %w", key, err)
	}
}
