package watcher

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/merge"
)

func TestResultString(t *testing.T) {
	at := time.Date(2026, 12, 13, 15, 4, 5, 0, time.Local)
	a := merge.AgentRef{ID: "/wt/a", Name: "feat/a"}
	b := merge.AgentRef{ID: "/wt/b", Name: "feat/b"}
	tests := []struct {
		name string
		r    Result
		want string
	}{
		{
			"updated with overlap and conflict",
			Result{
				Kind: ResultUpdated, Time: at, Agent: Agent{Name: "feat/a"},
				Changes:   []FileChange{{Kind: Modified, Path: "shared.go"}, {Kind: Renamed, OldPath: "a.go", Path: "b.go"}},
				Overlaps:  []OverlapRef{{File: "shared.go", Agents: []merge.AgentRef{a, b}}},
				Conflicts: []merge.Conflict{{A: a, B: b, Files: []merge.FileConflict{{Path: "shared.go", Type: merge.ConflictContent}}}},
			},
			"15:04:05 updated feat/a: 2 changed (M shared.go, R a.go -> b.go) | overlaps: shared.go [feat/a, feat/b] | conflicts: feat/a x feat/b: shared.go (content)",
		},
		{
			"removed",
			Result{Kind: ResultRemoved, Time: at, Agent: Agent{Name: "feat/b"}},
			"15:04:05 removed feat/b | overlaps: none | conflicts: none",
		},
		{
			"error on one line",
			Result{Kind: ResultError, Time: at, Err: errors.New("git failed:\nfatal: bad")},
			`15:04:05 error: git failed:\nfatal: bad`,
		},
		{
			"long lists are cut",
			Result{Kind: ResultUpdated, Time: at, Agent: Agent{Name: "x"}, Changes: []FileChange{
				{Kind: Added, Path: "1"}, {Kind: Added, Path: "2"}, {Kind: Added, Path: "3"},
				{Kind: Added, Path: "4"}, {Kind: Added, Path: "5"}, {Kind: Added, Path: "6"}, {Kind: Added, Path: "new\nline"},
			}},
			`15:04:05 updated x: 7 changed (A 1, A 2, A 3, A 4, A 5, +2 more) | overlaps: none | conflicts: none`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.r.String()
			if got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
			if strings.ContainsAny(got, "\n\r") {
				t.Fatalf("not one line: %q", got)
			}
		})
	}
}
