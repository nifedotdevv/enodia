package merge

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseMergeTree(t *testing.T) {
	tree := strings.Repeat("a", 40)
	tests := []struct {
		name    string
		in      string
		want    []string
		wantErr bool
	}{
		{"clean", tree + "\x00", nil, false},
		{"conflicts with messages", tree + "\x00z.go\x00a.go\x00\x001\x00a.go\x00CONFLICT (contents)\x00Merge conflict in a.go\n\x00", []string{"a.go", "z.go"}, false},
		{"conflicts without messages", tree + "\x00b.go\x00", []string{"b.go"}, false},
		{"duplicates removed", tree + "\x00a.go\x00a.go\x00\x00", []string{"a.go"}, false},
		{"odd file names", tree + "\x00dir/a b.go\x00new\nline\x00\x00", []string{"dir/a b.go", "new\nline"}, false},
		{"sha256 tree", strings.Repeat("b", 64) + "\x00x\x00\x00", []string{"x"}, false},
		{"empty output", "", nil, true},
		{"not an ID", "merge-tree: nonexistent - not something we can merge\n", nil, true},
		{"short ID", "abc123\x00", nil, true},
		{"uppercase ID", strings.Repeat("A", 40) + "\x00", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMergeTree([]byte(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
