package hooks

import (
	"strings"
	"testing"
)

// TestInstallMCP: a new file, an existing file with the user's servers in
// its own layout, a moved binary, a foreign "enodia" server; uninstall
// gives back the same bytes.
func TestInstallMCP(t *testing.T) {
	out, err := InstallMCP(nil, exe)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "mcpServers": {
    "enodia": {
      "type": "stdio",
      "command": "/home/user/go/bin/enodia",
      "args": [
        "mcp"
      ]
    }
  }
}
`
	if string(out) != want {
		t.Errorf("new file:\n%s\nwant:\n%s", out, want)
	}
	if st, _ := FindMCP(out, exe); !st.Found || !st.Current {
		t.Errorf("FindMCP of a new file: %+v", st)
	}
	if again, _ := InstallMCP(out, exe); string(again) != string(out) {
		t.Errorf("a second install changed the file:\n%s", again)
	}
	back, removed, err := UninstallMCP(out, exe)
	if err != nil || !removed || !IsEmptyObject(back) {
		t.Errorf("uninstall of a new file: %q, %v, %v", back, removed, err)
	}

	mine := "{\n    \"mcpServers\": {\n        \"db\": {\"command\": \"pg-mcp\", \"args\": []}\n    },\n    \"other\": true\n}\n"
	out, err = InstallMCP([]byte(mine), exe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\"db\": {\"command\": \"pg-mcp\", \"args\": []},\n        \"enodia\": {\n            \"type\": \"stdio\",") {
		t.Errorf("into the user's servers, in four spaces:\n%s", out)
	}
	if back, removed, _ = UninstallMCP(out, exe); !removed || string(back) != mine {
		t.Errorf("uninstall did not give back the user's file:\n%s", back)
	}
	if out, _ = InstallMCP([]byte(`{"other":1}`), exe); string(out) != `{"other":1,"mcpServers":{"enodia":{"type":"stdio","command":"/home/user/go/bin/enodia","args":["mcp"]}}}` {
		t.Errorf("one-line file: %s", out)
	}
	if back, _, _ = UninstallMCP(out, exe); string(back) != `{"other":1}` {
		t.Errorf("one-line uninstall: %s", back)
	}

	moved := strings.ReplaceAll(want, "/home/user/go/bin/enodia", "/old/enodia")
	if st, _ := FindMCP([]byte(moved), exe); !st.Found || st.Current || st.Command != "/old/enodia" {
		t.Errorf("FindMCP of a moved binary: %+v", st)
	}
	if out, _ = InstallMCP([]byte(moved), exe); string(out) != want {
		t.Errorf("install over a moved binary:\n%s", out)
	}
	withEnv := `{"mcpServers":{"enodia":{"type":"stdio","command":"/home/user/go/bin/enodia","args":["mcp"],"env":{"X":"1"}}}}`
	if out, _ = InstallMCP([]byte(withEnv), exe); string(out) != withEnv {
		t.Errorf("install dropped the user's env: %s", out)
	}

	foreign := `{"mcpServers":{"enodia":{"command":"npx","args":["some-enodia-server"]}}}`
	if _, err := InstallMCP([]byte(foreign), exe); err == nil {
		t.Error("install over another server named enodia should be refused")
	}
	if back, removed, _ := UninstallMCP([]byte(foreign), exe); removed || string(back) != foreign {
		t.Errorf("uninstall touched another server named enodia: %s", back)
	}
	if _, err := InstallMCP([]byte(`[1]`), exe); err == nil {
		t.Error("a file that is not an object should be refused")
	}
}
