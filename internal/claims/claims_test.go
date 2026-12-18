package claims

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	agentA = Agent{ID: "/w/a", Name: "feat/a", Branch: "feat/a"}
	agentB = Agent{ID: "/w/b", Name: "feat/b", Branch: "feat/b"}
	agentC = Agent{ID: "/w/c", Name: "feat/c", Branch: "feat/c"}
	t0     = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
)

func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

func newTestTracker() *Tracker {
	tr := NewTracker()
	n := 0
	tr.NewID = func() string { n++; return fmt.Sprintf("e%d", n) }
	return tr
}

// owners renders the claims as "path=agent(kind)", sorted by path.
func owners(tr *Tracker) string {
	var parts []string
	for _, c := range tr.Claims() {
		kind := "first"
		if c.Kind == Explicit {
			kind = "explicit"
		}
		parts = append(parts, fmt.Sprintf("%s=%s(%s)", c.Path, strings.TrimPrefix(c.Agent.Name, "feat/"), kind))
	}
	return strings.Join(parts, " ")
}

// events renders events as "op path agent kind".
func events(es []Event) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = fmt.Sprintf("%s %s %s %s", e.Op, e.Path, strings.TrimPrefix(e.Agent.Name, "feat/"), e.Kind)
	}
	return out
}

func TestApply(t *testing.T) {
	claims := map[string]Claim{}
	steps := []struct {
		e       Event
		changed bool
	}{
		{Event{Op: OpClaim, Path: "x", Agent: agentA, Kind: FirstChange}, true},
		{Event{Op: OpClaim, Path: "x", Agent: agentA, Kind: FirstChange}, false}, // same claim again
		{Event{Op: OpClaim, Path: "x", Agent: agentB, Kind: Explicit}, false},    // held by another agent
		{Event{Op: OpClaim, Path: "x", Agent: agentA, Kind: Explicit}, true},     // the holder changes its kind
		{Event{Op: OpRelease, Path: "x", Agent: agentB, Kind: Explicit}, false},  // not B's
		{Event{Op: OpRelease, Path: "y", Agent: agentA, Kind: Explicit}, false},  // nobody's
		{Event{Op: OpRelease, Path: "x", Agent: agentA, Kind: Explicit}, true},
		{Event{Op: "bogus", Path: "x", Agent: agentA}, false},
	}
	for i, s := range steps {
		if got := apply(claims, s.e); got != s.changed {
			t.Errorf("step %d (%s %s by %s): changed = %v, want %v", i, s.e.Op, s.e.Path, s.e.Agent.Name, got, s.changed)
		}
	}
	if len(claims) != 0 {
		t.Errorf("claims left: %v", claims)
	}
}

// TestFirstChangePassesOn: the first agent to change a file owns it until
// its change is gone, then the claim passes to the agent that has been
// changing it longest; with nobody left, the file is free.
func TestFirstChangePassesOn(t *testing.T) {
	tr := newTestTracker()
	tr.Changed(agentA, []string{"money.go"}, at(0))
	tr.Changed(agentB, []string{"money.go", "api.go"}, at(1))
	tr.Changed(agentC, []string{"money.go"}, at(2))
	if got, want := owners(tr), "api.go=b(first) money.go=a(first)"; got != want {
		t.Fatalf("owners = %q, want %q", got, want)
	}
	c, _ := tr.On("money.go")
	if c.Since != at(0) || c.Agent != agentA {
		t.Errorf("money.go claim = %+v, want A's since %v", c, at(0))
	}

	tr.Changed(agentA, nil, at(3)) // A's change is gone (undone, or merged into the base)
	if got, want := owners(tr), "api.go=b(first) money.go=b(first)"; got != want {
		t.Fatalf("after A's change is gone: owners = %q, want %q (B has been changing it longer than C)", got, want)
	}
	tr.Removed(agentB.ID, at(4))
	if got, want := owners(tr), "money.go=c(first)"; got != want {
		t.Fatalf("after B is removed: owners = %q, want %q", got, want)
	}
	tr.Changed(agentC, []string{"other.go"}, at(5))
	if got, want := owners(tr), "other.go=c(first)"; got != want {
		t.Fatalf("after C stops changing money.go: owners = %q, want %q", got, want)
	}

	want := []string{
		"claim money.go a first_change",
		"claim api.go b first_change",
		"release money.go a first_change",
		"claim money.go b first_change",
		"release api.go b first_change",
		"release money.go b first_change",
		"claim money.go c first_change",
		"release money.go c first_change",
		"claim other.go c first_change",
	}
	got := tr.Take()
	if !reflect.DeepEqual(events(got), want) {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(events(got), "\n"), strings.Join(want, "\n"))
	}
	for i, e := range got {
		if e.ID != fmt.Sprintf("e%d", i+1) || e.Time.IsZero() {
			t.Errorf("event %d: ID %q, time %v", i, e.ID, e.Time)
		}
	}
	if tr.Pending() != 0 {
		t.Errorf("Take left %d pending", tr.Pending())
	}
}

// TestSameTimeTieBreak: agents seen changing a file at the same moment
// are ordered by name.
func TestSameTimeTieBreak(t *testing.T) {
	tr := newTestTracker()
	tr.Claim(agentC, []string{"x"}, at(0))
	tr.Changed(agentB, []string{"x"}, at(1))
	tr.Changed(agentA, []string{"x"}, at(1))
	tr.Release(agentC, []string{"x"}, at(2))
	if got, want := owners(tr), "x=a(first)"; got != want {
		t.Errorf("owners = %q, want %q", got, want)
	}
}

func TestExplicitClaims(t *testing.T) {
	tr := newTestTracker()
	tr.Changed(agentA, []string{"money.go"}, at(0))

	got := tr.Claim(agentB, []string{"notes.md", "money.go"}, at(1))
	if got[0].Result != Claimed || got[0].Claim == nil || got[0].Claim.Agent != agentB || got[0].Claim.Kind != Explicit {
		t.Errorf("claiming a free file: %+v", got[0])
	}
	if got[1].Result != Taken || got[1].Claim == nil || got[1].Claim.Agent != agentA {
		t.Errorf("claiming A's file: %+v, want taken by A", got[1])
	}

	// A explicit claim on A's own first-change file upgrades it.
	got = tr.Claim(agentA, []string{"money.go"}, at(2))
	if got[0].Result != Claimed || got[0].Claim.Kind != Explicit {
		t.Errorf("A claiming its own file: %+v", got[0])
	}
	got = tr.Claim(agentA, []string{"money.go"}, at(3))
	if got[0].Result != Already {
		t.Errorf("claiming again: %+v, want already", got[0])
	}

	// An explicit claim outlives the change.
	tr.Changed(agentA, nil, at(4))
	if got, want := owners(tr), "money.go=a(explicit) notes.md=b(explicit)"; got != want {
		t.Fatalf("owners = %q, want %q", got, want)
	}

	// Releasing: not B's, B's, and a first-change claim.
	tr.Changed(agentB, []string{"money.go", "b.go"}, at(5))
	got = tr.Release(agentB, []string{"money.go", "notes.md", "b.go"}, at(6))
	if got[0].Result != NotClaimed || got[0].Claim.Agent != agentA {
		t.Errorf("B releasing A's file: %+v", got[0])
	}
	if got[1].Result != Released || got[1].Claim != nil {
		t.Errorf("B releasing its file: %+v", got[1])
	}
	if got[2].Result != WhileChange || got[2].Claim.Kind != FirstChange {
		t.Errorf("B releasing a first-change claim: %+v", got[2])
	}

	// A releases money.go while B changes it: it passes to B.
	got = tr.Release(agentA, []string{"money.go"}, at(7))
	if got[0].Result != Released || got[0].Claim == nil || got[0].Claim.Agent != agentB || got[0].Claim.Kind != FirstChange {
		t.Errorf("A releasing money.go: %+v, want it passed to B", got[0])
	}
	if got, want := owners(tr), "b.go=b(first) money.go=b(first)"; got != want {
		t.Errorf("owners = %q, want %q", got, want)
	}
}

// TestExplicitReleaseFallsBackToOwnChange: releasing an explicit claim on
// a file the agent still changes, with nobody else changing it, leaves
// the agent a first-change claim.
func TestExplicitReleaseFallsBackToOwnChange(t *testing.T) {
	tr := newTestTracker()
	tr.Claim(agentA, []string{"x"}, at(0))
	tr.Changed(agentA, []string{"x"}, at(1))
	got := tr.Release(agentA, []string{"x"}, at(2))
	if got[0].Result != Released || got[0].Claim == nil || got[0].Claim.Kind != FirstChange || got[0].Claim.Agent != agentA {
		t.Errorf("release: %+v", got[0])
	}
}

// TestRestart: claims loaded from the log keep their owners while the
// agents report again, in any order; claims of agents that are gone go
// once every agent has reported.
func TestRestart(t *testing.T) {
	loaded := []Claim{
		{Path: "money.go", Agent: agentA, Kind: FirstChange, Since: at(0)},
		{Path: "notes.md", Agent: agentA, Kind: Explicit, Since: at(1)},
		{Path: "old.go", Agent: agentC, Kind: Explicit, Since: at(2)}, // C's worktree was removed while the daemon was down
		{Path: "done.go", Agent: agentB, Kind: FirstChange, Since: at(3)},
	}
	tr := newTestTracker()
	tr.Load(loaded)

	tr.Changed(agentB, []string{"money.go"}, at(10)) // B first, though A owns money.go
	if c, _ := tr.On("money.go"); c.Agent != agentA || c.Since != at(0) {
		t.Errorf("money.go after B reports: %+v, want A's claim kept", c)
	}
	if _, ok := tr.On("done.go"); ok {
		t.Error("done.go: B reported no change to it, so its first-change claim should go")
	}
	tr.Changed(agentA, []string{"money.go"}, at(11))
	if _, ok := tr.On("old.go"); !ok {
		t.Error("old.go went before every agent had reported")
	}
	tr.Ready(map[string]bool{agentA.ID: true, agentB.ID: true}, at(12))
	if got, want := owners(tr), "money.go=a(first) notes.md=a(explicit)"; got != want {
		t.Errorf("owners = %q, want %q", got, want)
	}
	want := []string{"release done.go b first_change", "release old.go c explicit"}
	if got := events(tr.Take()); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}

// TestRebase: another writer moved the log. Their claims win; this
// tracker's events land on top where they still apply.
func TestRebase(t *testing.T) {
	tr := newTestTracker()
	tr.Changed(agentA, []string{"a.go", "shared.go"}, at(0))
	tr.Claim(agentB, []string{"b.md"}, at(1))
	batch := tr.Take()                        // a write carried these, and failed
	tr.Claim(agentB, []string{"c.md"}, at(2)) // pending since

	theirs := []Claim{
		{Path: "shared.go", Agent: agentC, Kind: Explicit, Since: at(0)}, // they gave it to C
		{Path: "z.go", Agent: agentC, Kind: Explicit, Since: at(0)},
	}
	live := map[string]bool{agentA.ID: true, agentB.ID: true, agentC.ID: true}
	tr.Rebase(theirs, batch, live, at(3))
	if got, want := owners(tr), "a.go=a(first) b.md=b(explicit) c.md=b(explicit) shared.go=c(explicit) z.go=c(explicit)"; got != want {
		t.Errorf("owners = %q, want %q", got, want)
	}
	want := []string{"claim a.go a first_change", "claim b.md b explicit", "claim c.md b explicit"}
	if got := events(tr.Take()); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q, want %q (A's claim on shared.go no longer applies)", got, want)
	}

	// Once ready, a rebase also drops claims of agents that are not live.
	tr.Ready(live, at(4))
	tr.Take()
	tr.Rebase(append(tr.Claims(), Claim{Path: "ghost.go", Agent: Agent{ID: "/w/gone", Name: "gone"}, Kind: Explicit}), nil, live, at(5))
	if _, ok := tr.On("ghost.go"); ok {
		t.Error("a claim of an agent that is not live survived the rebase")
	}
}

func TestRequeue(t *testing.T) {
	tr := newTestTracker()
	tr.Claim(agentA, []string{"x"}, at(0))
	batch := tr.Take()
	tr.Claim(agentA, []string{"y"}, at(1))
	tr.Requeue(batch)
	if got, want := events(tr.Take()), []string{"claim x a explicit", "claim y a explicit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}
