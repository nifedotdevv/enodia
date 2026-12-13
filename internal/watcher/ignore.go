package watcher

import (
	"bytes"
	"context"
	"errors"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// ignoreBatch caps how many paths go to one check-ignore call.
const ignoreBatch = 1000

// ignoredPaths returns the subset of rels that git ignores in the worktree
// at dir, using `git check-ignore -z --stdin` in batches. rels are
// slash-separated and relative to dir; they need not exist. Tracked files
// are never reported as ignored, even when a pattern matches them.
func ignoredPaths(ctx context.Context, g *gitx.Git, dir string, rels []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	for start := 0; start < len(rels); start += ignoreBatch {
		batch := rels[start:min(start+ignoreBatch, len(rels))]
		var in bytes.Buffer
		for _, r := range batch {
			in.WriteString(r)
			in.WriteByte(0)
		}
		out, err := g.RunWith(ctx, dir, gitx.Opts{Stdin: in.Bytes()}, "check-ignore", "-z", "--stdin")
		if err != nil {
			// Exit 1 means none of the paths is ignored.
			var gerr *gitx.Error
			if errors.As(err, &gerr) && gerr.ExitCode == 1 {
				continue
			}
			return nil, err
		}
		for _, p := range bytes.Split(out, []byte{0}) {
			if len(p) > 0 {
				ignored[string(p)] = true
			}
		}
	}
	return ignored, nil
}
