package claims

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Ref is the claims log's ref.
const Ref = gitx.RefPrefix + "claims"

// Version is the claims.json format's version. A log written by a newer
// version is read as an error, never overwritten.
const Version = 1

// ErrMoved is wrapped by Write's error when the ref was no longer at the
// commit the write expected: something else moved it, and nothing was
// overwritten.
var ErrMoved = errors.New("the claims ref moved")

// file is claims.json.
type file struct {
	V      int     `json:"v"`
	Claims []Claim `json:"claims"` // sorted by path
}

// Log reads and writes the claims log of one repository.
type Log struct {
	Git *gitx.Git
	Dir string // any folder in the repository
}

// Read returns the commit the ref points at and its claims. Both are
// empty if the ref does not exist.
func (l Log) Read(ctx context.Context) (string, []Claim, error) {
	tip, err := l.tip(ctx)
	if err != nil || tip == "" {
		return "", nil, err
	}
	data, err := l.Git.Run(ctx, l.Dir, "cat-file", "blob", tip+":claims.json")
	if err != nil {
		return "", nil, fmt.Errorf("%s is at %s, which has no readable claims.json: %w", Ref, tip, err)
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return "", nil, fmt.Errorf("%s at %s: claims.json: %w", Ref, tip, err)
	}
	if f.V != Version {
		return "", nil, fmt.Errorf("%s at %s: claims.json has version %d; this Enodia reads version %d", Ref, tip, f.V, Version)
	}
	return tip, f.Claims, nil
}

// tip returns the ref's commit, or "" if the ref does not exist.
func (l Log) tip(ctx context.Context) (string, error) {
	out, err := l.Git.Run(ctx, l.Dir, "rev-parse", "--verify", "--quiet", Ref)
	if err != nil {
		var gerr *gitx.Error
		if errors.As(err, &gerr) && gerr.ExitCode == 1 && len(bytes.TrimSpace(out)) == 0 {
			return "", nil // no such ref
		}
		return "", fmt.Errorf("reading %s: %w", Ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Write appends a commit holding claims and events to the log and moves
// the ref to it, but only from old (the commit the caller last read or
// wrote; "" if the ref did not exist). If the ref has moved, the error
// wraps ErrMoved and the ref stays where it is. Write returns the new
// commit. Only git objects and the ref are written.
func (l Log) Write(ctx context.Context, old string, claims []Claim, events []Event, now time.Time) (string, error) {
	if claims == nil {
		claims = []Claim{}
	}
	cj, err := json.MarshalIndent(file{V: Version, Claims: claims}, "", "  ")
	if err != nil {
		return "", err
	}
	var ev bytes.Buffer
	enc := json.NewEncoder(&ev) // one event per line
	for _, e := range events {
		if err := enc.Encode(e); err != nil {
			return "", err
		}
	}
	claimsBlob, err := l.object(ctx, append(cj, '\n'))
	if err != nil {
		return "", err
	}
	eventsBlob, err := l.object(ctx, ev.Bytes())
	if err != nil {
		return "", err
	}
	listing := fmt.Sprintf("100644 blob %s\tclaims.json\n100644 blob %s\tevents.jsonl\n", claimsBlob, eventsBlob)
	out, err := l.Git.RunWith(ctx, l.Dir, gitx.Opts{Stdin: []byte(listing)}, "mktree")
	if err != nil {
		return "", fmt.Errorf("writing the claims tree: %w", err)
	}
	tree := strings.TrimSpace(string(out))

	args := []string{"commit-tree", tree}
	if old != "" {
		args = append(args, "-p", old)
	}
	args = append(args, "--no-gpg-sign", "-m", fmt.Sprintf("enodia claims: %d live, %d %s", len(claims), len(events), plural(len(events), "event", "events")))
	out, err = l.Git.RunWith(ctx, l.Dir, gitx.Opts{Env: identity(now)}, args...)
	if err != nil {
		return "", fmt.Errorf("writing the claims commit: %w", err)
	}
	commit := strings.TrimSpace(string(out))

	expect := old
	if expect == "" {
		expect = strings.Repeat("0", len(commit)) // the ref must not exist yet
	}
	if _, err := l.Git.Run(ctx, l.Dir, "update-ref", Ref, commit, expect); err != nil {
		// Tell a ref that moved apart from any other failure.
		if tip, terr := l.tip(ctx); terr == nil && tip != old {
			return "", fmt.Errorf("%w: expected %s, found %s", ErrMoved, describe(old), describe(tip))
		}
		return "", fmt.Errorf("moving %s: %w", Ref, err)
	}
	return commit, nil
}

// Init creates the log with no claims if the ref does not exist. It
// returns the ref's commit, how many claims it holds, and whether Init
// created it. Running it again, or while a daemon writes, is safe.
func (l Log) Init(ctx context.Context, now time.Time) (string, int, bool, error) {
	tip, claims, err := l.Read(ctx)
	if err != nil || tip != "" {
		return tip, len(claims), false, err
	}
	commit, err := l.Write(ctx, "", nil, nil, now)
	if errors.Is(err, ErrMoved) { // created meanwhile, by a daemon or another init
		tip, claims, err := l.Read(ctx)
		return tip, len(claims), false, err
	}
	return commit, 0, err == nil, err
}

func (l Log) object(ctx context.Context, data []byte) (string, error) {
	out, err := l.Git.RunWith(ctx, l.Dir, gitx.Opts{Stdin: data}, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", fmt.Errorf("writing a claims object: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// identity is Enodia's fixed author and committer, so claims commits never
// depend on the user's identity, dated now.
func identity(now time.Time) []string {
	date := fmt.Sprintf("%d +0000", now.Unix())
	return []string{
		"GIT_AUTHOR_NAME=enodia", "GIT_AUTHOR_EMAIL=enodia", "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=enodia", "GIT_COMMITTER_EMAIL=enodia", "GIT_COMMITTER_DATE=" + date,
	}
}

func describe(commit string) string {
	if commit == "" {
		return "no ref"
	}
	return commit
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
