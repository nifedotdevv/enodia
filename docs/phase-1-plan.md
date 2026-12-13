# Phase 1 plan: Watch

## Goal

Get the branch watcher, overlap detection and `enodia status` working with two local agents.

**Gate:** Enodia flags a conflict between two agents before any merge.

## How each step runs

1. **Plan:** decide the API, the git commands and the tests.
2. **Code and tests:** write them together.
3. **Checks:** `make test`, `go vet ./...` and `go test -race ./...` must all pass.
4. **Review:** read the diff against the PRD's design and safety rules.
5. **Commit:** one commit per step.

## Testing layers

| Layer | What it covers | How |
| --- | --- | --- |
| Unit | Pure logic: parsers, allowlists, the overlap index | Table-driven Go tests, no git |
| Integration | Real git behaviour | Throwaway repos in `t.TempDir()` with worktrees and scripted edits; git config isolated so no test can prompt |
| End-to-end | The daemon and CLI working together | Scripted "agents" editing worktrees while the daemon runs |
| Real-agent demo | The gate | Two real harness sessions, one about to break the other |

## Steps

| Step | Goal | Acceptance test |
| --- | --- | --- |
| 1.1 Worktree discovery | A `gitx` wrapper that is the only place git runs (subcommand allowlist, timeout, clean env), plus a parser for `git worktree list --porcelain -z`; each worktree is an agent | Allowlist unit tests; a temp repo with a main worktree and two linked worktrees (one detached) is discovered with the right paths, branches and agent IDs |
| 1.2 Change snapshot | Capture each worktree's state, uncommitted work included, as a git tree using a temp index, then list changed files as one diff from the merge-base to that tree | Committed, uncommitted, new, deleted, renamed and gitignored files are reported correctly; the real index bytes and `git status --porcelain` are unchanged afterwards |
| 1.3 Overlap index | In-memory map from each file to the agents changing it, safe for concurrent use | Unit tests for overlaps, no false overlaps, agent removal and stable ordering; concurrent updates pass under `-race` |
| 1.4 Conflict check | Run `git merge-tree --write-tree` on snapshot trees, but only for agent pairs that share files; and, once the base branch has moved past an agent's merge base, on the agent's snapshot against the base's tip, but only if the base changed one of the agent's files | Two worktrees editing the same lines are reported as a conflict; non-overlapping pairs are never merged; a commit on the base that conflicts with an agent's uncommitted work is reported as `<agent> vs <base>`; when one agent's work is merged into the base, its conflict with another agent turns into that agent's conflict with the base, with no gap |
| 1.5 Event-driven watcher | `fsnotify` plus a debounce (about 0.5 s) triggers re-snapshots, with no polling | An edit in a worktree updates its snapshot within 2 s; idle CPU stays near zero |
| 1.6 Daemon and status | `enodia up` runs the daemon on a user-only Unix socket; `enodia status` lists agents, branches, overlaps and conflicts | End-to-end: two scripted agents create a conflict and `enodia status` shows it |
| 1.7 Gate | `make e2e`: the real binary with scripted agents, run in CI; and the [gate demo](#gate-demo) with two real Claude Code sessions, run by hand | The end-to-end test flags conflicts between two agents and between an agent and main before any merge, and Enodia itself never merges or commits; the demo does the same with real agents |

## Gate demo

The gate: two real Claude Code sessions change the same code, and Enodia flags the conflict before anything is merged. `make e2e` covers the same ground with scripted agents; this is the run with real ones. Plan on about 20 minutes, with five terminals.

### 1. Prepare

```sh
cd ~/projects/enodia && make build
export PATH="$HOME/projects/enodia/bin:$PATH"    # in every terminal below
```

### 2. Create the sample project (terminal 1)

A small Go program in which one function, `FormatPrice`, is used in all five files.

```sh
mkdir -p ~/enodia-gate/shop && cd ~/enodia-gate/shop
git init -b main
cat > go.mod <<'EOF'
module example.com/shop

go 1.22
EOF
cat > .gitignore <<'EOF'
/shop
EOF
cat > money.go <<'EOF'
package main

import "fmt"

// FormatPrice renders an amount in cents as dollars, e.g. 1999 -> "$19.99".
func FormatPrice(cents int) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}
EOF
cat > cart.go <<'EOF'
package main

import "strconv"

// Item is one line in a cart.
type Item struct {
	Name  string
	Cents int
	Qty   int
}

// Total returns the cart's total in cents.
func Total(items []Item) int {
	sum := 0
	for _, it := range items {
		sum += it.Cents * it.Qty
	}
	return sum
}

// Lines renders each item with its price.
func Lines(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name+" x"+strconv.Itoa(it.Qty)+": "+FormatPrice(it.Cents*it.Qty))
	}
	return out
}
EOF
cat > invoice.go <<'EOF'
package main

import "strings"

// Invoice renders a cart as a plain-text invoice.
func Invoice(customer string, items []Item) string {
	var b strings.Builder
	b.WriteString("Invoice for " + customer + "\n")
	for _, line := range Lines(items) {
		b.WriteString("  " + line + "\n")
	}
	b.WriteString("Total: " + FormatPrice(Total(items)) + "\n")
	return b.String()
}
EOF
cat > main.go <<'EOF'
package main

import "fmt"

func main() {
	items := []Item{{Name: "Coffee", Cents: 450, Qty: 2}, {Name: "Bagel", Cents: 299, Qty: 1}}
	fmt.Print(Invoice("Ada", items))
	fmt.Println("Cheapest item:", FormatPrice(299))
}
EOF
cat > money_test.go <<'EOF'
package main

import "testing"

func TestFormatPrice(t *testing.T) {
	for cents, want := range map[int]string{0: "$0.00", 5: "$0.05", 1999: "$19.99"} {
		if got := FormatPrice(cents); got != want {
			t.Errorf("FormatPrice(%d) = %q, want %q", cents, got, want)
		}
	}
}
EOF
go build && go test ./... && ./shop
git add -A && git commit -m "Sample shop project"
git worktree add -b agent/rename ../shop-rename
git worktree add -b agent/ctx ../shop-ctx
```

`./shop` prints an invoice ending in `Total: $11.99`. The commit uses your own git config, so it may ask to unlock your signing key as usual. `.gitignore` keeps the `shop` binary the agents build out of their changes.

### 3. Start Enodia (terminals 1, 2 and 3)

Terminal 1:

```sh
cd ~/enodia-gate/shop && enodia up
```

Note the log path it prints. Terminal 2, the live view:

```sh
cd ~/enodia-gate/shop && watch -n1 enodia status
```

(On macOS, `brew install watch` first.) It should list `agent/ctx` and `agent/rename` with 0 changed, no overlaps and no conflicts.

Terminal 3, the conflict timer. It prints a line each time the conflict list changes, with how long after the newest edit it appeared, and a `status failed` line if `enodia status` itself fails (it gives up after 2 s, which can happen on a machine short of memory):

```sh
cat > ~/enodia-gate/conflict-timer.py <<'EOF'
# Prints a line each time Enodia's conflict list changes, with how long
# after the newest edit (any agent's latest file change) it appeared.
import datetime, json, subprocess, time

seen, failed = None, None
while True:
    p = subprocess.run(["enodia", "status", "--json"], capture_output=True, text=True)
    stamp = datetime.datetime.now().strftime("%H:%M:%S.%f")[:-3]
    if p.returncode != 0:
        # A failed call says nothing about conflicts: report it once, keep the last list.
        msg = (p.stderr.strip().splitlines() or [f"exit {p.returncode}"])[0]
        if msg != failed:
            print(stamp, "status failed:", msg, flush=True)
            failed = msg
        time.sleep(0.1)
        continue
    if failed:
        print(stamp, "status answers again", flush=True)
        failed = None
    st = json.loads(p.stdout)
    conflicts = sorted({
        f"{c['a']['name']} {'vs' if c['b'].get('base') else 'x'} {c['b']['name']}: {c['file']} ({c['type']})"
        for c in st.get("conflicts", [])
    })
    if conflicts != seen:
        now = datetime.datetime.now().astimezone()
        edits = [datetime.datetime.fromisoformat(a["last_change"]) for a in st.get("agents", []) if a.get("last_change")]
        after = f"  [{(now - max(edits)).total_seconds():.2f} s after the newest edit]" if edits and conflicts else ""
        print(now.strftime("%H:%M:%S.%f")[:-3], "; ".join(conflicts) or "no conflicts", after, flush=True)
        seen = conflicts
    time.sleep(0.1)
EOF
cd ~/enodia-gate/shop && python3 ~/enodia-gate/conflict-timer.py
```

### 4. Start the agents (terminals 4 and 5)

Start both within a few seconds of each other, and approve their edits and `go` commands as they ask.

Terminal 4, agent A:

```sh
cd ~/enodia-gate/shop-rename && claude
```

```text
Rename the function FormatPrice to FormatAmount everywhere in this Go project: its definition, its doc comment, every caller and the test. Then run go build and go test ./... and fix anything that fails. Work only in this folder. Do not commit, and do not run git commands that change branches or history.
```

Terminal 5, agent B:

```sh
cd ~/enodia-gate/shop-ctx && claude
```

```text
Add a ctx context.Context as the first parameter of FormatPrice and update every caller. Thread the context through the functions that call it: Lines and Invoice take a ctx as their first parameter too, main creates one with context.Background(), and the test passes context.Background(). Then run go build and go test ./... and fix anything that fails. Work only in this folder. Do not commit, and do not run git commands that change branches or history.
```

### 5. What you should see

- **Each agent's first save** raises its CHANGED count within about a second.
- **Overlaps** lists a file as soon as both agents have changed it.
- **Conflicts** lists a file as soon as both have changed the same lines: first `money.go` (both change the `FormatPrice` line), then each file with a call. The timer prints each change about 0.5 to 1 s after the edit that caused it. Nothing has been merged or committed: `git -C ~/enodia-gate/shop log --oneline --all` still shows only your one commit.
- **If Claude Code's Bash sandbox is on**, files such as `.bashrc`, `.gitconfig` and `.claude/settings.json` can show up as new in both agents, and so under Overlaps, while a sandboxed command runs. They are the sandbox's empty placeholders, removed when the command ends; they never conflict.

A rehearsal with scripted edits in place of the agents ended like this:

```text
Overlaps (5)
  cart.go        agent/ctx, agent/rename
  invoice.go     agent/ctx, agent/rename
  main.go        agent/ctx, agent/rename
  money.go       agent/ctx, agent/rename
  money_test.go  agent/ctx, agent/rename

Conflicts (5)
  content  cart.go        agent/ctx x agent/rename
  content  invoice.go     agent/ctx x agent/rename
  content  main.go        agent/ctx x agent/rename
  content  money.go       agent/ctx x agent/rename
  content  money_test.go  agent/ctx x agent/rename
```

and the timer printed `agent/ctx x agent/rename: money.go (content)   [0.71 s after the newest edit]` for the first conflict. Real agents may touch the files in another order, or change lines that do not collide, so the exact list can differ.

### 6. Check Enodia was right (terminal 1)

When both agents have finished, commit each one's work and let git do the real merge check, which changes nothing:

```sh
cd ~/enodia-gate/shop
git -C ../shop-rename add -A && git -C ../shop-rename commit -m "Rename FormatPrice to FormatAmount"
git -C ../shop-ctx add -A && git -C ../shop-ctx commit -m "Add a context parameter to FormatPrice"
git merge-tree --write-tree --name-only agent/rename agent/ctx
```

The lines after the first one (a tree ID), up to the blank line, are the files that really conflict. Compare them with Enodia's list.

Then land agent A's work on main:

```sh
git merge --ff-only agent/rename
```

Within about a second, status shows the same files as `agent/ctx vs main`, and the timer goes straight from the `x` lines to the `vs main` lines with no `no conflicts` line in between. (Its "after the newest edit" figure means nothing for this line: it counts from an edit, not from the merge.)

### 7. Record

| What | Result |
| --- | --- |
| First conflicting edit to detection (timer, first conflict line) | |
| Slowest detection seen (timer) | |
| Files Enodia flagged as conflicts | |
| Files `git merge-tree` reports as conflicts | |
| False alarms (flagged, but merge-tree merges them cleanly) | |
| Missed conflicts (merge-tree conflicts Enodia never flagged) | |
| Did `agent/ctx vs main` replace the pair conflict with no gap? | |
| Daemon memory: `ps -o rss= -p <pid>` (KB; the pid is in status) | |
| Anything confusing in `enodia status` | |

### 8. Clean up

```sh
cd ~/enodia-gate/shop && enodia down
cd ~ && rm -rf ~/enodia-gate
```

## Known limitations

- **Tracked files inside ignored folders are not watched.** The watcher skips any folder that `git check-ignore` reports as ignored, so a file that was force-added (`git add -f`) inside an ignored folder, such as `build/keep.txt` under a `build/` rule, does not trigger a snapshot when edited. Its changes still appear in the next snapshot that another edit triggers.
- **Repositories using git's reftable backend do not get HEAD or base-branch events.** The engine watches each worktree's `HEAD` file, the base branch's loose ref file and `packed-refs`; with `extensions.refStorage=reftable` those files are not where refs live. A branch switch that changes no file, or a base-branch move, is then noticed at the agent's next edit.
