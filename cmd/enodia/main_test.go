package main

import (
	"bytes"
	"strings"
	"testing"
)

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
