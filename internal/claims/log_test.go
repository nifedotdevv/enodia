package claims_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/claims"
	"github.com/nifedotdevv/enodia/internal/gittest"
	"github.com/nifedotdevv/enodia/internal/gitx"
)

var (
	agentA = claims.Agent{ID: "/w/a", Name: "feat/a", Branch: "feat/a"}
	now    = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
)

func TestLogReadWrite(t *testing.T) {
	r := gittest.NewRepo(t)
	ctx := context.Background()
	log := claims.Log{Git: r.Git(), Dir: r.Dir}

	tip, got, err := log.Read(ctx)
	if err != nil || tip != "" || got != nil {
		t.Fatalf("Read with no ref = %q, %v, %v; want nothing", tip, got, err)
	}

	live := []claims.Claim{{Path: "money.go", Agent: agentA, Kind: claims.FirstChange, Since: now}}
	evs := []claims.Event{{ID: "e1", Op: claims.OpClaim, Path: "money.go", Agent: agentA, Kind: claims.FirstChange, Time: now}}
	first, err := log.Write(ctx, "", live, evs, now)
	if err != nil {
		t.Fatal(err)
	}
	tip, got, err = log.Read(ctx)
	if err != nil || tip != first || !reflect.DeepEqual(got, live) {
		t.Fatalf("Read = %q, %+v, %v; want %q, %+v", tip, got, err, first, live)
	}

	// The commit: Enodia's identity, the real time, no parent, and the
	// two files, with one event per line.
	if got := r.Run(r.Dir, "log", "-1", "--format=%an <%ae> %cn <%ce> %ct %P|%s", claims.Ref); got != "enodia <enodia> enodia <enodia> 1797588000 |enodia claims: 1 live, 1 event" {
		t.Errorf("first commit: %q", got)
	}
	if got := r.Run(r.Dir, "ls-tree", "--name-only", claims.Ref); got != "claims.json\nevents.jsonl" {
		t.Errorf("tree: %q", got)
	}
	var e claims.Event
	if err := json.Unmarshal([]byte(r.Run(r.Dir, "cat-file", "blob", claims.Ref+":events.jsonl")), &e); err != nil || !reflect.DeepEqual(e, evs[0]) {
		t.Errorf("events.jsonl: %+v, %v", e, err)
	}

	// The next write appends.
	second, err := log.Write(ctx, first, nil, []claims.Event{{ID: "e2", Op: claims.OpRelease, Path: "money.go", Agent: agentA, Kind: claims.FirstChange, Time: now}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Run(r.Dir, "rev-parse", claims.Ref+"^"); got != first {
		t.Errorf("second commit's parent = %s, want %s", got, first)
	}
	if _, got, _ := log.Read(ctx); len(got) != 0 {
		t.Errorf("claims after release: %+v", got)
	}

	// A write from a stale commit never overwrites: from first, or as if
	// the ref did not exist.
	for _, old := range []string{first, ""} {
		_, err := log.Write(ctx, old, live, nil, now)
		if !errors.Is(err, claims.ErrMoved) {
			t.Errorf("Write from %q: %v, want ErrMoved", old, err)
		}
		if got := r.Run(r.Dir, "rev-parse", claims.Ref); got != second {
			t.Errorf("after a stale write from %q the ref is at %s, want %s", old, got, second)
		}
	}
}

func TestLogInit(t *testing.T) {
	r := gittest.NewRepo(t)
	ctx := context.Background()
	log := claims.Log{Git: r.Git(), Dir: r.Dir}
	tip, n, created, err := log.Init(ctx, now)
	if err != nil || !created || tip == "" || n != 0 {
		t.Fatalf("first Init = %q, %d, %v, %v", tip, n, created, err)
	}
	if _, err := log.Write(ctx, tip, []claims.Claim{{Path: "x", Agent: agentA, Kind: claims.Explicit, Since: now}}, nil, now); err != nil {
		t.Fatal(err)
	}
	again, n, created, err := log.Init(ctx, now)
	if err != nil || created || again == tip || n != 1 {
		t.Fatalf("second Init = %q, %d, %v, %v; want the existing log with 1 claim", again, n, created, err)
	}
}

func TestLogReadRefusesWhatItCannotRead(t *testing.T) {
	r := gittest.NewRepo(t)
	ctx := context.Background()
	log := claims.Log{Git: r.Git(), Dir: r.Dir}

	// A ref at a commit with no claims.json: the user's HEAD, say.
	r.Run(r.Dir, "update-ref", claims.Ref, "HEAD")
	if _, _, err := log.Read(ctx); err == nil || !strings.Contains(err.Error(), "no readable claims.json") {
		t.Errorf("Read of a commit without claims.json: %v", err)
	}

	// A log from a newer Enodia.
	r.Run(r.Dir, "update-ref", claims.Ref, newerLog(t, r))
	if _, _, err := log.Read(ctx); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Errorf("Read of a version 2 log: %v", err)
	}
}

// newerLog writes a commit whose claims.json has version 2.
func newerLog(t *testing.T, r *gittest.Repo) string {
	t.Helper()
	run := func(stdin string, args ...string) string {
		t.Helper()
		out, err := r.Git().RunWith(context.Background(), r.Dir, gitx.Opts{Stdin: []byte(stdin)}, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	blob := run(`{"v":2,"claims":[]}`, "hash-object", "-w", "--stdin")
	tree := run("100644 blob "+blob+"\tclaims.json\n", "mktree")
	return run("", "commit-tree", tree, "--no-gpg-sign", "-m", "newer")
}
