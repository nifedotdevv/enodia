// Package overlap keeps an in-memory index from each file to the agents
// changing it, so merge checks run only for agents that share files. It is
// pure logic, holds no git state and is safe for concurrent use.
package overlap

import (
	"sort"
	"sync"
)

// Overlap is a file that two or more agents are changing.
type Overlap struct {
	File   string
	Agents []string // sorted
}

// Index maps files to the agents changing them. The zero value is ready to
// use. Paths are compared exactly, so callers should pass git's
// repository-relative, slash-separated paths.
type Index struct {
	mu      sync.RWMutex
	byAgent map[string]map[string]struct{} // agent → files
	byFile  map[string]map[string]struct{} // file → agents
}

// New returns an empty index.
func New() *Index { return &Index{} }

// Update replaces the set of files an agent is changing. An empty set
// removes the agent.
func (ix *Index) Update(agent string, files []string) {
	next := make(map[string]struct{}, len(files))
	for _, f := range files {
		next[f] = struct{}{}
	}

	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.byAgent == nil {
		ix.byAgent = map[string]map[string]struct{}{}
		ix.byFile = map[string]map[string]struct{}{}
	}
	prev := ix.byAgent[agent]
	for f := range prev {
		if _, keep := next[f]; !keep {
			ix.unlink(f, agent)
		}
	}
	for f := range next {
		if _, had := prev[f]; !had {
			agents := ix.byFile[f]
			if agents == nil {
				agents = map[string]struct{}{}
				ix.byFile[f] = agents
			}
			agents[agent] = struct{}{}
		}
	}
	if len(next) == 0 {
		delete(ix.byAgent, agent)
	} else {
		ix.byAgent[agent] = next
	}
}

// Remove drops an agent and all its files.
func (ix *Index) Remove(agent string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for f := range ix.byAgent[agent] {
		ix.unlink(f, agent)
	}
	delete(ix.byAgent, agent)
}

// unlink removes agent from file's set, dropping the set when empty. The
// caller holds the write lock.
func (ix *Index) unlink(file, agent string) {
	agents := ix.byFile[file]
	delete(agents, agent)
	if len(agents) == 0 {
		delete(ix.byFile, file)
	}
}

// Overlaps lists every file changed by two or more agents, sorted by file,
// with each file's agents sorted. The result is a fresh copy.
func (ix *Index) Overlaps() []Overlap {
	ix.mu.RLock()
	var out []Overlap
	for f, agents := range ix.byFile {
		if len(agents) < 2 {
			continue
		}
		o := Overlap{File: f, Agents: make([]string, 0, len(agents))}
		for a := range agents {
			o.Agents = append(o.Agents, a)
		}
		out = append(out, o)
	}
	ix.mu.RUnlock()

	for _, o := range out {
		sort.Strings(o.Agents)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}
