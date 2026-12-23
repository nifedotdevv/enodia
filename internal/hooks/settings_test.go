package hooks

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const exe = "/home/user/go/bin/enodia"

// settingsFiles are settings files as people have them: written by Claude
// Code (JSON.stringify with two spaces), by hand with tabs or on one line,
// with Windows line endings, with their own hooks on the same events.
var settingsFiles = map[string]string{
	"claude code, permissions and own hooks": `{
  "permissions": {
    "allow": [
      "Bash(go test:*)",
      "Read(//home/user/notes/**)"
    ],
    "deny": []
  },
  "env": {
    "GOFLAGS": "-count=1",
    "NOTE": "<b>&amp; ünïcödé</b>"
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/bin/audit-bash",
            "timeout": 5
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "notify-send done"
          }
        ]
      }
    ]
  },
  "cleanupPeriodDays": 1.50
}`,
	"two groups on PreToolUse, SessionStart there": `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Edit",
        "hooks": [{"type": "command", "command": "lint-on-edit"}]
      },
      {
        "matcher": "Write",
        "hooks": [{"type": "command", "command": "lint-on-write"}]
      }
    ],
    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [{"type": "command", "command": "echo hello", "args": ["hook", "claude-code"]}]
      }
    ]
  }
}
`,
	"tabs, no hooks": "{\n\t\"model\": \"haiku\",\n\t\"permissions\": {\n\t\t\"allow\": [\"Read\"]\n\t}\n}\n",
	"one line":       `{"permissions":{"allow":["Bash(ls:*)"]},"model":"haiku"}`,
	"one key":        "{\n  \"model\": \"haiku\"\n}",
	"empty object":   "{}",
	"windows lines":  "{\r\n  \"model\": \"haiku\",\r\n  \"hooks\": {\r\n    \"Stop\": []\r\n  }\r\n}\r\n",
	"hand-written enodia line, not ours": `{
  "hooks": {
    "PreToolUse": [
      {"hooks": [{"type": "command", "command": "enodia hook claude-code"}]}
    ]
  }
}`,
}

// TestInstallSettings: install keeps every other setting and hook and
// adds exactly Enodia's three; a second install changes nothing; an
// install from a moved binary replaces Enodia's hooks; uninstall gives
// back the original bytes.
func TestInstallSettings(t *testing.T) {
	for name, orig := range settingsFiles {
		t.Run(name, func(t *testing.T) {
			out, err := InstallSettings([]byte(orig), exe)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(out) {
				t.Fatalf("not valid JSON:\n%s", out)
			}
			checkInstalled(t, out, exe)
			if got, want := withoutEnodia(t, out), decode(t, []byte(orig)); !reflect.DeepEqual(got, want) {
				t.Errorf("other settings changed:\ngot  %v\nwant %v\n%s", got, want, out)
			}
			if strings.Contains(orig, "\r\n") && strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
				t.Errorf("mixed line endings:\n%q", out)
			}

			again, err := InstallSettings(out, exe)
			if err != nil || string(again) != string(out) {
				t.Errorf("second install changed the file (%v):\n%s", err, again)
			}

			moved, err := InstallSettings(out, "/opt/enodia/bin/enodia")
			if err != nil {
				t.Fatal(err)
			}
			checkInstalled(t, moved, "/opt/enodia/bin/enodia")

			for what, file := range map[string][]byte{"install": out, "moved install": moved} {
				back, n, err := UninstallSettings(file, exe)
				if err != nil || n != len(Entries) {
					t.Errorf("uninstall after %s: removed %d, %v", what, n, err)
				}
				if string(back) != orig && !(orig == "" && IsEmptyObject(back)) {
					t.Errorf("uninstall after %s did not give back the original:\ngot  %q\nwant %q", what, back, orig)
				}
			}
		})
	}
}

func checkInstalled(t *testing.T, data []byte, command string) {
	t.Helper()
	found, err := FindInstalled(data, exe)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != len(Entries) {
		t.Fatalf("found %+v, want %d Enodia hooks:\n%s", found, len(Entries), data)
	}
	for i, e := range Entries {
		if f := found[i]; f.Event != e.Event || f.Matcher != e.Matcher || f.Command != command || !f.Current {
			t.Errorf("hook %d = %+v, want %+v running %s", i, f, e, command)
		}
	}
}

func decode(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%v:\n%s", err, data)
	}
	return v
}

// withoutEnodia decodes a settings file and drops Enodia's groups, and
// the events and "hooks" object they leave empty, independently of
// UninstallSettings.
func withoutEnodia(t *testing.T, data []byte) any {
	v := decode(t, data).(map[string]any)
	hooks, _ := v["hooks"].(map[string]any)
	for ev, groups := range hooks {
		var keep []any
		for _, g := range groups.([]any) {
			hs := g.(map[string]any)["hooks"].([]any)
			h := hs[0].(map[string]any)
			args, _ := h["args"].([]any)
			if len(hs) == 1 && len(args) == 2 && args[0] == "hook" && strings.HasSuffix(h["command"].(string), "/enodia") {
				continue
			}
			keep = append(keep, g)
		}
		if len(keep) == 0 && len(groups.([]any)) > 0 {
			delete(hooks, ev)
		} else if keep != nil {
			hooks[ev] = keep
		}
	}
	if hooks != nil && len(hooks) == 0 {
		delete(v, "hooks")
	}
	return v
}

// TestInstallSettingsText: the exact text for a new file and for Claude
// Code's layout, so the formatting is what Claude Code itself writes.
func TestInstallSettingsText(t *testing.T) {
	out, err := InstallSettings(nil, exe)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Read|Edit|Write|NotebookEdit|Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      },
      {
        "matcher": "mcp__enodia__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ],
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ],
    "SubagentStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "matcher": "Agent|Edit|Write|NotebookEdit",
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ],
    "SubagentStop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/user/go/bin/enodia",
            "args": [
              "hook",
              "claude-code"
            ],
            "timeout": 1,
            "onFailure": "continue"
          }
        ]
      }
    ]
  }
}
`
	if string(out) != want {
		t.Errorf("new file:\n%s\nwant:\n%s", out, want)
	}
	back, n, err := UninstallSettings(out, exe)
	if err != nil || n != len(Entries) || !IsEmptyObject(back) {
		t.Errorf("uninstall of a new file: %q, %d, %v; want {}", back, n, err)
	}

	// Into an existing PreToolUse array, in the file's own indentation.
	out, err = InstallSettings([]byte("{\n    \"hooks\": {\n        \"PreToolUse\": [\n            {\"hooks\": []}\n        ]\n    }\n}"), exe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "            {\"hooks\": []},\n            {\n                \"matcher\": \"Read|Edit|Write|NotebookEdit|Bash\",\n") ||
		!strings.Contains(string(out), "        ],\n        \"SessionStart\": [\n            {\n                \"hooks\": [\n") {
		t.Errorf("four-space file:\n%s", out)
	}
	out, _ = InstallSettings([]byte(`{"model":"haiku"}`), exe)
	if strings.Contains(string(out), "\n") || !strings.HasPrefix(string(out), `{"model":"haiku","hooks":{"PreToolUse":[{"matcher":"Read|Edit|Write|NotebookEdit|Bash","hooks":[{"type":"command",`) {
		t.Errorf("one-line file:\n%s", out)
	}
}

// TestUninstallSettingsKeepsOthers: a hook someone added to Enodia's
// matcher group stays, with its group; a hook that only looks like
// Enodia's is not touched; a file without Enodia's hooks is unchanged.
func TestUninstallSettingsKeepsOthers(t *testing.T) {
	out, _ := InstallSettings([]byte("{\n  \"model\": \"haiku\"\n}"), exe)
	mixed := strings.Replace(string(out), `"onFailure": "continue"
          }
        ]
      }
    ],
    "SessionStart"`, `"onFailure": "continue"
          },
          {
            "type": "command",
            "command": "my-own-read-hook"
          }
        ]
      }
    ],
    "SessionStart"`, 1)
	if mixed == string(out) {
		t.Fatal("test setup: no PreToolUse group to add to")
	}
	back, n, err := UninstallSettings([]byte(mixed), exe)
	if err != nil || n != len(Entries) {
		t.Fatalf("removed %d, %v", n, err)
	}
	want := `{
  "model": "haiku",
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "mcp__enodia__.*",
        "hooks": [
          {
            "type": "command",
            "command": "my-own-read-hook"
          }
        ]
      }
    ]
  }
}`
	if string(back) != want {
		t.Errorf("got:\n%s\nwant:\n%s", back, want)
	}

	for _, orig := range []string{settingsFiles["hand-written enodia line, not ours"], settingsFiles["one line"], "{}"} {
		back, n, err := UninstallSettings([]byte(orig), exe)
		if err != nil || n != 0 || string(back) != orig {
			t.Errorf("uninstall from a file without Enodia's hooks: %d, %v:\n%s", n, err, back)
		}
	}
}

// TestSettingsRefused: a file that is not a JSON object, or whose hooks
// are not where Claude Code reads them, is refused, never rewritten.
func TestSettingsRefused(t *testing.T) {
	for _, bad := range []string{`{"hooks": `, `[]`, `"x"`, `{"hooks": []}`, `{"hooks": {"PreToolUse": {}}}`, "{} // comment"} {
		if out, err := InstallSettings([]byte(bad), exe); err == nil {
			t.Errorf("install into %q: %s, want an error", bad, out)
		}
	}
	for _, bad := range []string{`{"hooks": `, `[]`} {
		if _, _, err := UninstallSettings([]byte(bad), exe); err == nil {
			t.Errorf("uninstall from %q: want an error", bad)
		}
	}
}

// TestIsEnodiaHook: the binary by name or by its exact path, with exactly
// the hook arguments, in a command hook.
func TestIsEnodiaHook(t *testing.T) {
	for _, tc := range []struct {
		typ, command string
		args         []string
		want         bool
	}{
		{"command", "/usr/local/bin/enodia", HookArgs, true},
		{"command", `C:\tools\enodia.exe`, HookArgs, false}, // backslashes are not separators here
		{"command", "/tmp/build/enodia.test", HookArgs, false},
		{"command", "/x/test-binary", HookArgs, true}, // the running binary, by path
		{"command", "/usr/local/bin/enodia", []string{"hook", "codex"}, false},
		{"command", "/usr/local/bin/enodia", nil, false},
		{"http", "/usr/local/bin/enodia", HookArgs, false},
		{"command", "enodia hook claude-code", nil, false},
	} {
		if got := IsEnodiaHook(tc.typ, tc.command, tc.args, "/x/test-binary"); got != tc.want {
			t.Errorf("IsEnodiaHook(%q, %q, %q) = %v", tc.typ, tc.command, tc.args, got)
		}
	}
}
