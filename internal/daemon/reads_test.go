package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestReadsRemembered: a session agent's Read records the version of the
// file it is about to see, and its own confirmed Write the version it
// wrote; a call from no session, or of a missing file, records nothing.
// SessionEnd forgets them.
func TestReadsRemembered(t *testing.T) {
	dir := t.TempDir()
	repo := resolve(dir)
	path := filepath.Join(repo, "notes.txt")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	s := newStore(repo, "main", "v", 1, t0)
	key := markKey{repo, "notes.txt", hookID("s1", "a1")}
	read := func(session, agent, file string) {
		s.checkEdit(CheckEditRequest{Event: EventPreToolUse, Tool: "Read", SessionID: session, AgentID: agent, Cwd: repo, Path: filepath.Join(repo, file)}, t0)
	}

	read("", "", "notes.txt")
	read("s1", "a1", "missing.txt")
	if len(s.sub.reads) != 0 {
		t.Fatalf("reads with no session, or of a missing file: %+v", s.sub.reads)
	}
	read("s1", "a1", "notes.txt")
	v1, _ := statVersion(path)
	if r, ok := s.sub.reads[key]; !ok || r.ver != v1 {
		t.Fatalf("after a Read: %+v, want %+v", s.sub.reads, v1)
	}

	time.Sleep(10 * time.Millisecond) // a different modification time
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2, _ := statVersion(path)
	if v2 == v1 {
		t.Fatal("the file's version did not change")
	}
	s.agentEvent(AgentEventRequest{Event: EventPostToolUse, Tool: "Write", ToolUseID: "t1", SessionID: "s1", AgentID: "a1", Cwd: repo, Path: path}, t0)
	if r := s.sub.reads[key]; r.ver != v2 {
		t.Errorf("after its own Write: %+v, want %+v", r.ver, v2)
	}

	s.agentEvent(AgentEventRequest{Event: EventSessionEnd, SessionID: "s1", Cwd: repo}, t0)
	if len(s.sub.reads) != 0 {
		t.Errorf("after SessionEnd: %+v", s.sub.reads)
	}
}
