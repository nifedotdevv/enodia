package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseGitVersion(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantMajor int
		wantMinor int
		wantErr   bool
	}{
		{"plain", "git version 2.38.0", 2, 38, false},
		{"trailing newline", "git version 2.43.0\n", 2, 43, false},
		{"windows", "git version 2.38.1.windows.1", 2, 38, false},
		{"apple", "git version 2.37.0 (Apple Git-136)", 2, 37, false},
		{"two parts", "git version 2.40", 2, 40, false},
		{"rc", "git version 2.45.0-rc1", 2, 45, false},
		{"major 3", "git version 3.0.0", 3, 0, false},
		{"empty", "", 0, 0, true},
		{"garbage", "not git", 0, 0, true},
		{"missing minor", "git version 2", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			major, minor, err := parseGitVersion(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseGitVersion(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if major != tt.wantMajor || minor != tt.wantMinor {
				t.Errorf("parseGitVersion(%q) = %d.%d, want %d.%d", tt.in, major, minor, tt.wantMajor, tt.wantMinor)
			}
		})
	}
}

func TestGitVersionAtLeast(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"git version 2.38.1.windows.1", true},
		{"git version 2.37.0 (Apple Git-136)", false},
		{"git version 2.38.0", true},
		{"git version 2.53.0", true},
		{"git version 1.99.0", false},
		{"git version 3.0.0", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			major, minor, err := parseGitVersion(tt.in)
			if err != nil {
				t.Fatalf("parseGitVersion(%q): %v", tt.in, err)
			}
			if got := gitVersionAtLeast(major, minor, minGitMajor, minGitMinor); got != tt.want {
				t.Errorf("gitVersionAtLeast(%d.%d) = %v, want %v", major, minor, got, tt.want)
			}
		})
	}
}

func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"version"}, 0},
		{[]string{"help"}, 0},
		{[]string{}, 2},
		{[]string{"bogus"}, 2},
		{[]string{"init"}, 1},
		{[]string{"up"}, 1},
		{[]string{"status"}, 1},
		{[]string{"claim", "main.go"}, 1},
		{[]string{"install", "claude-code"}, 1},
		{[]string{"claim"}, 2},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			if got := run(tt.args, &out, &errOut); got != tt.want {
				t.Errorf("run(%v) = %d, want %d", tt.args, got, tt.want)
			}
		})
	}
}

func TestVersionOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"version"}, &out, &errOut)
	if !strings.Contains(out.String(), "0.0.1-dev") {
		t.Errorf("version output = %q, want it to contain 0.0.1-dev", out.String())
	}
}
