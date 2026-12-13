package overlap

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"sync"
	"testing"
)

func TestOverlaps(t *testing.T) {
	type update struct {
		agent string
		files []string
	}
	tests := []struct {
		name    string
		updates []update
		remove  []string
		want    []Overlap
	}{
		{name: "empty index", want: nil},
		{
			name:    "one agent never overlaps itself",
			updates: []update{{"a", []string{"x.go", "x.go", "y.go"}}},
			want:    nil,
		},
		{
			name: "two agents share one file",
			updates: []update{
				{"feat/payments", []string{"billing/invoice.go", "go.mod"}},
				{"feat/billing-ui", []string{"ui/page.tsx", "billing/invoice.go"}},
			},
			want: []Overlap{{File: "billing/invoice.go", Agents: []string{"feat/billing-ui", "feat/payments"}}},
		},
		{
			name: "no false overlaps on similar paths",
			updates: []update{
				{"a", []string{"pkg/a", "pkg/a.go", "Pkg/A.go", "pkg/a/b.go"}},
				{"b", []string{"pkg/a.go.orig", "pkg/b.go", "pkg/A.go", "pkg/a/b.go/"}},
			},
			want: nil,
		},
		{
			name: "several files and agents, sorted",
			updates: []update{
				{"c", []string{"z.go", "m.go"}},
				{"a", []string{"m.go", "z.go", "only-a.go"}},
				{"b", []string{"m.go"}},
			},
			want: []Overlap{
				{File: "m.go", Agents: []string{"a", "b", "c"}},
				{File: "z.go", Agents: []string{"a", "c"}},
			},
		},
		{
			name: "update replaces the agent's files",
			updates: []update{
				{"a", []string{"x.go"}},
				{"b", []string{"x.go"}},
				{"a", []string{"y.go"}}, // a stopped touching x.go
			},
			want: nil,
		},
		{
			name: "empty update removes the agent",
			updates: []update{
				{"a", []string{"x.go"}},
				{"b", []string{"x.go"}},
				{"c", []string{"x.go"}},
				{"b", nil},
			},
			want: []Overlap{{File: "x.go", Agents: []string{"a", "c"}}},
		},
		{
			name: "remove drops the agent from every file",
			updates: []update{
				{"a", []string{"x.go", "y.go"}},
				{"b", []string{"x.go", "y.go"}},
				{"c", []string{"y.go"}},
			},
			remove: []string{"a"},
			want:   []Overlap{{File: "y.go", Agents: []string{"b", "c"}}},
		},
		{
			name:    "removing an unknown agent is a no-op",
			updates: []update{{"a", []string{"x.go"}}, {"b", []string{"x.go"}}},
			remove:  []string{"nobody"},
			want:    []Overlap{{File: "x.go", Agents: []string{"a", "b"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ix Index // the zero value must work
			for _, u := range tt.updates {
				ix.Update(u.agent, u.files)
			}
			for _, a := range tt.remove {
				ix.Remove(a)
			}
			if got := ix.Overlaps(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Overlaps() = %v, want %v", got, tt.want)
			}
			checkInvariants(t, &ix)
		})
	}
}

func TestPairs(t *testing.T) {
	ix := New()
	if got := ix.Pairs(); len(got) != 0 {
		t.Fatalf("empty index Pairs() = %v", got)
	}
	ix.Update("c", []string{"shared.go", "c-only.go"})
	ix.Update("a", []string{"shared.go", "ab.go", "a-only.go"})
	ix.Update("b", []string{"ab.go", "shared.go"})
	ix.Update("d", []string{"d-only.go"}) // shares nothing: never paired

	want := []Pair{
		{A: "a", B: "b", Files: []string{"ab.go", "shared.go"}},
		{A: "a", B: "c", Files: []string{"shared.go"}},
		{A: "b", B: "c", Files: []string{"shared.go"}},
	}
	if got := ix.Pairs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Pairs() =\n%v\nwant\n%v", got, want)
	}

	ix.Remove("c")
	want = []Pair{{A: "a", B: "b", Files: []string{"ab.go", "shared.go"}}}
	if got := ix.Pairs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after Remove(c): Pairs() = %v, want %v", got, want)
	}
}

func TestRemoveLastAgentFreesEverything(t *testing.T) {
	ix := New()
	ix.Update("a", []string{"x", "y"})
	ix.Update("b", []string{"y", "z"})
	ix.Remove("a")
	ix.Update("b", nil)
	if len(ix.byAgent) != 0 || len(ix.byFile) != 0 {
		t.Fatalf("index not empty: byAgent=%v byFile=%v", ix.byAgent, ix.byFile)
	}
}

func TestOverlapsReturnsCopies(t *testing.T) {
	ix := New()
	files := []string{"x.go"}
	ix.Update("a", files)
	ix.Update("b", files)
	files[0] = "changed-by-caller.go" // must not reach the index

	got := ix.Overlaps()
	got[0].Agents[0] = "mutated"
	want := []Overlap{{File: "x.go", Agents: []string{"a", "b"}}}
	if again := ix.Overlaps(); !reflect.DeepEqual(again, want) {
		t.Fatalf("index affected by caller mutation: %v", again)
	}
}

// TestConcurrentUse hammers one index from many goroutines; run with -race.
// Each writer ends by setting a known file set, so the final state is
// checked against a brute-force answer.
func TestConcurrentUse(t *testing.T) {
	const (
		writers = 8
		readers = 4
		rounds  = 500
	)
	files := []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"}
	ix := New()
	final := map[string][]string{}

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		agent := fmt.Sprintf("agent-%d", w)
		final[agent] = []string{files[w%len(files)], files[(w+1)%len(files)]}
		wg.Add(1)
		go func(agent string, seed int64, last []string) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for i := 0; i < rounds; i++ {
				if rng.Intn(10) == 0 {
					ix.Remove(agent)
					continue
				}
				var set []string
				for _, f := range files {
					if rng.Intn(2) == 0 {
						set = append(set, f)
					}
				}
				ix.Update(agent, set)
			}
			ix.Update(agent, last)
		}(agent, int64(w), final[agent])
	}
	stop := make(chan struct{})
	var rg sync.WaitGroup
	for r := 0; r < readers; r++ {
		rg.Add(1)
		go func() {
			defer rg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, p := range ix.Pairs() {
					if p.A >= p.B || len(p.Files) == 0 {
						t.Errorf("bad pair mid-run: %v", p)
						return
					}
				}
				for _, o := range ix.Overlaps() {
					if len(o.Agents) < 2 || !sort.StringsAreSorted(o.Agents) {
						t.Errorf("bad overlap mid-run: %v", o)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	rg.Wait()

	if got, want := ix.Overlaps(), bruteForce(final); !reflect.DeepEqual(got, want) {
		t.Fatalf("final Overlaps() = %v, want %v", got, want)
	}
	checkInvariants(t, ix)
}

// bruteForce computes overlaps directly from agent → files.
func bruteForce(sets map[string][]string) []Overlap {
	byFile := map[string][]string{}
	for agent, files := range sets {
		for _, f := range files {
			byFile[f] = append(byFile[f], agent)
		}
	}
	var out []Overlap
	for f, agents := range byFile {
		if len(agents) >= 2 {
			sort.Strings(agents)
			out = append(out, Overlap{File: f, Agents: agents})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}

// checkInvariants verifies both maps agree and hold no empty sets.
func checkInvariants(t *testing.T, ix *Index) {
	t.Helper()
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for agent, files := range ix.byAgent {
		if len(files) == 0 {
			t.Errorf("agent %q kept with no files", agent)
		}
		for f := range files {
			if _, ok := ix.byFile[f][agent]; !ok {
				t.Errorf("byAgent has %s→%s but byFile does not", agent, f)
			}
		}
	}
	for f, agents := range ix.byFile {
		if len(agents) == 0 {
			t.Errorf("file %q kept with no agents", f)
		}
		for a := range agents {
			if _, ok := ix.byAgent[a][f]; !ok {
				t.Errorf("byFile has %s→%s but byAgent does not", f, a)
			}
		}
	}
}
