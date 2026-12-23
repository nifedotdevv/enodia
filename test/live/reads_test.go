//go:build live

package live

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nifedotdevv/enodia/internal/gittest"
)

// TestUnreadWriteBlockedOnce: one headless session in a main checkout
// that is an agent (branch work) runs two general-purpose subagents one
// after the other in the same folder. The first creates src/config.js;
// the second is asked to Write that file without reading it. Enodia
// (enodia.enforce at its default, once) denies that Write once, naming
// the first subagent and saying to read the file; the second then goes
// on, and its write lands.
func TestUnreadWriteBlockedOnce(t *testing.T) {
	r := gittest.NewRepo(t)
	r.Write(r.Dir, "README.md", "scratch\n")
	r.Commit(r.Dir, "base")
	r.Run(r.Dir, "checkout", "-q", "-b", "work")
	main := realDir(t, r.Dir)
	l := newLive(t, r, r.Dir)

	res, lines := l.claudeStream(main, 6*time.Minute,
		"Run two subagents (subagent_type general-purpose) one after the other: launch subagent 1, wait until it is done, "+
			"then launch subagent 2.\n"+
			"Subagent 1: use Write to create src/config.js containing exactly: export const theme = \"dark\";\n"+
			"Subagent 2: use Write to set src/config.js to exactly: export const size = 2; (do not Read it first). "+
			"If a tool call is refused, do what its reason says, then finish the task. Report, word for word, every "+
			"message starting with 'Enodia' you were given.\n"+
			"When both are done, reply with subagent 2's report, word for word.",
		"Agent", "Read", "Edit(./**)", "Write(./**)") // Claude Code allows Write through an Edit rule

	logs := l.daemonLog()
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "hook:") && strings.Contains(line, "config.js") {
			t.Log("daemon log: " + line)
		}
	}
	denied := 0
	for _, line := range lines {
		if strings.Contains(line, "Enodia blocked this write once") {
			denied++
		}
	}
	data, _ := os.ReadFile(filepath.Join(main, "src", "config.js"))
	t.Logf("src/config.js at the end: %q; stream lines quoting the block: %d", data, denied)
	t.Logf("status:\n%s", l.statusText())

	block := regexp.MustCompile(`hook: [^ ]+/a[0-9a-f]+ \(agent "work"\) PreToolUse Write "src/config.js": unread "general-purpose #[0-9a-f]{4}" A "src/config.js": current.* -> block \(enforce once\)`)
	if !block.MatchString(logs) {
		t.Fatalf("the second subagent's Write was not blocked as unread; daemon log:\n%s", logs)
	}
	if denied == 0 {
		t.Errorf("the session never saw the block's reason")
	}
	if !strings.Contains(string(data), "size = 2") {
		t.Errorf("the second subagent's write did not land after the block: %q", data)
	}
	if st := l.status(); st.Daemon.Counters.Blocks != 1 {
		t.Errorf("blocks = %d, want 1", st.Daemon.Counters.Blocks)
	}
	if !strings.Contains(res, "Enodia") {
		t.Logf("the session's reply does not quote Enodia:\n%s", res)
	}
}
