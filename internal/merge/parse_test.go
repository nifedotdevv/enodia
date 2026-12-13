package merge

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseMergeTree(t *testing.T) {
	tree := strings.Repeat("a", 40)
	fc := func(pairs ...string) []FileConflict {
		var out []FileConflict
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, FileConflict{Path: pairs[i], Type: ConflictType(pairs[i+1])})
		}
		return out
	}
	tests := []struct {
		name    string
		in      string
		want    []FileConflict
		wantErr bool
	}{
		{"clean", tree + "\x00", nil, false},
		{"conflicts with messages", tree + "\x00z.go\x00a.go\x00\x001\x00a.go\x00CONFLICT (contents)\x00CONFLICT (content): Merge conflict in a.go\n\x00",
			fc("a.go", "content", "z.go", "other"), false},
		{"conflicts without messages", tree + "\x00b.go\x00", fc("b.go", "other"), false},
		{"duplicates removed", tree + "\x00a.go\x00a.go\x00\x00", fc("a.go", "other"), false},
		{"odd file names", tree + "\x00dir/a b.go\x00new\nline\x00\x00", fc("dir/a b.go", "other", "new\nline", "other"), false},
		{"sha256 tree", strings.Repeat("b", 64) + "\x00x\x00\x00", fc("x", "other"), false},
		{"unknown conflict type", tree + "\x00x\x00\x001\x00x\x00CONFLICT (something new)\x00msg\n\x00", fc("x", "other"), false},
		{"messages for files not in the list are ignored", tree + "\x00x\x00\x001\x00y\x00CONFLICT (binary)\x00msg\n\x00", fc("x", "other"), false},
		{"truncated messages are ignored", tree + "\x00x\x00\x003\x00x\x00", fc("x", "other"), false},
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
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// realOutput is what git 2.53 printed for two branches that conflict in
// every common way (captured with `merge-tree --write-tree -z --name-only`).
const realOutput = "afe002ac6c241fe041aabd38fa6162fc90b8f974\x00addadd.txt\x00bin.dat\x00content.txt\x00fd~b\x00moddel.txt\x00rendel-a.txt\x00renren-a.txt\x00renren-b.txt\x00renren.txt\x00typ\x00typ~b\x00\x00" +
	"1\x00addadd.txt\x00Auto-merging\x00Auto-merging addadd.txt\n\x00" +
	"1\x00addadd.txt\x00CONFLICT (contents)\x00CONFLICT (add/add): Merge conflict in addadd.txt\n\x00" +
	"1\x00bin.dat\x00CONFLICT (binary)\x00warning: Cannot merge binary files: bin.dat (a vs. b)\n\x00" +
	"1\x00bin.dat\x00Auto-merging\x00Auto-merging bin.dat\n\x00" +
	"1\x00bin.dat\x00CONFLICT (contents)\x00CONFLICT (content): Merge conflict in bin.dat\n\x00" +
	"1\x00content.txt\x00Auto-merging\x00Auto-merging content.txt\n\x00" +
	"1\x00content.txt\x00CONFLICT (contents)\x00CONFLICT (content): Merge conflict in content.txt\n\x00" +
	"2\x00fd~b\x00fd\x00CONFLICT (file/directory)\x00CONFLICT (file/directory): directory in the way of fd from b; moving it to fd~b instead.\n\x00" +
	"1\x00fd~b\x00CONFLICT (modify/delete)\x00CONFLICT (modify/delete): fd~b deleted in a and modified in b.  Version b of fd~b left in tree.\n\x00" +
	"1\x00moddel.txt\x00CONFLICT (modify/delete)\x00CONFLICT (modify/delete): moddel.txt deleted in b and modified in a.  Version a of moddel.txt left in tree.\n\x00" +
	"2\x00rendel-a.txt\x00rendel.txt\x00CONFLICT (rename/delete)\x00CONFLICT (rename/delete): rendel.txt renamed to rendel-a.txt in a, but deleted in b.\n\x00" +
	"3\x00renren.txt\x00renren-a.txt\x00renren-b.txt\x00CONFLICT (rename/rename)\x00CONFLICT (rename/rename): renren.txt renamed to renren-a.txt in a and to renren-b.txt in b.\n\x00" +
	"2\x00typ\x00typ~b\x00CONFLICT (distinct modes)\x00CONFLICT (distinct types): typ had different types on each side; renamed one of them so each can be recorded somewhere.\n\x00"

func TestParseMergeTreeRealOutput(t *testing.T) {
	got, err := parseMergeTree([]byte(realOutput))
	if err != nil {
		t.Fatal(err)
	}
	want := []FileConflict{
		{"addadd.txt", ConflictAddAdd},
		{"bin.dat", ConflictBinary},
		{"content.txt", ConflictContent},
		{"fd~b", ConflictFileDirectory},
		{"moddel.txt", ConflictModifyDelete},
		{"rendel-a.txt", ConflictRenameDelete},
		{"renren-a.txt", ConflictRenameRename},
		{"renren-b.txt", ConflictRenameRename},
		{"renren.txt", ConflictRenameRename},
		{"typ", ConflictFileType},
		{"typ~b", ConflictFileType},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}
