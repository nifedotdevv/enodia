// Command loghook is a Claude Code hook for the Phase 2 hooks spike. It
// appends each hook payload it receives on stdin, as one JSON line, to the
// file named by -log, and exits 0 with no output, so it changes nothing.
//
// For the spike's experiments it can also answer: -reply prints a file
// (a JSON decision) on stdout, -stderr prints a message on stderr, and
// -exit sets the exit code (2 blocks). It is not part of Enodia.
//
//	loghook -log /tmp/hooks.jsonl [-tag name] [-reply file] [-stderr msg] [-exit code]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Environ()))
}

// record is one logged hook call.
type record struct {
	Tag      string            `json:"tag,omitempty"`
	Start    time.Time         `json:"start"`  // when loghook began
	Micros   int64             `json:"micros"` // loghook's own run time, before the write
	PID      int               `json:"pid"`    // loghook's process
	PPID     int               `json:"ppid"`   // who started it (Claude Code, or sh -c)
	Cwd      string            `json:"cwd"`    // loghook's working folder
	Env      map[string]string `json:"env"`    // CLAUDE_PROJECT_DIR and the names of other CLAUDE_* variables
	Payload  json.RawMessage   `json:"payload,omitempty"`
	BadInput string            `json:"bad_input,omitempty"` // stdin, if it was not JSON
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer, environ []string) int {
	start := time.Now()
	fs := flag.NewFlagSet("loghook", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", "", "file to append one JSON line per call to (required)")
	tag := fs.String("tag", "", "label saved with each line")
	reply := fs.String("reply", "", "file whose contents to print on stdout")
	msg := fs.String("stderr", "", "message to print on stderr")
	code := fs.Int("exit", 0, "exit code")
	if err := fs.Parse(args); err != nil || *logPath == "" {
		fmt.Fprintln(stderr, "loghook: -log is required")
		return 1 // a non-blocking error: the action goes ahead
	}

	in, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "loghook:", err)
		return 1
	}
	rec := record{Tag: *tag, Start: start, PID: os.Getpid(), PPID: os.Getppid(), Env: claudeEnv(environ)}
	rec.Cwd, _ = os.Getwd()
	if json.Valid(in) {
		rec.Payload = in
	} else {
		rec.BadInput = string(in)
	}
	rec.Micros = time.Since(start).Microseconds()
	line, err := json.Marshal(rec)
	if err != nil {
		fmt.Fprintln(stderr, "loghook:", err)
		return 1
	}
	f, err := os.OpenFile(*logPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		fmt.Fprintln(stderr, "loghook:", err)
		return 1
	}
	// One write per line: appends from hooks running in parallel do not mix.
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		fmt.Fprintln(stderr, "loghook:", werr)
		return 1
	}

	if *reply != "" {
		out, err := os.ReadFile(*reply)
		if err != nil {
			fmt.Fprintln(stderr, "loghook:", err)
			return 1
		}
		stdout.Write(out)
	}
	if *msg != "" {
		fmt.Fprintln(stderr, *msg)
	}
	return *code
}

// claudeEnv keeps CLAUDE_PROJECT_DIR's value and only the names of the
// other CLAUDE_* variables, whose values can hold tokens.
func claudeEnv(environ []string) map[string]string {
	out := map[string]string{}
	var names []string
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case k == "CLAUDE_PROJECT_DIR":
			out[k] = v
		case strings.HasPrefix(k, "CLAUDE_"):
			names = append(names, k)
		}
	}
	sort.Strings(names)
	out["names"] = strings.Join(names, ",")
	return out
}
