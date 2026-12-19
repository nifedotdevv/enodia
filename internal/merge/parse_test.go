package merge

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseMergeTree(t *testing.T) {
	tree := strings.Repeat("a", 40)
	blob := func(c string) string { return strings.Repeat(c, 40) }
	// stage is one conflicted-file line.
	stage := func(n, path string) string { return "100644 " + blob(n) + " " + n + "\t" + path + "\x00" }
	fc := func(pairs ...string) []FileConflict {
		var out []FileConflict
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, FileConflict{Path: pairs[i], Type: ConflictType(pairs[i+1]),
				Base: Entry{"100644", blob("1")}, A: Entry{"100644", blob("2")}, B: Entry{"100644", blob("3")}})
		}
		return out
	}
	all := func(path string) string { return stage("1", path) + stage("2", path) + stage("3", path) }
	tests := []struct {
		name    string
		in      string
		want    []FileConflict
		wantErr bool
	}{
		{"clean", tree + "\x00", nil, false},
		{"conflicts with messages", tree + "\x00" + all("z.go") + all("a.go") + "\x001\x00a.go\x00CONFLICT (contents)\x00CONFLICT (content): Merge conflict in a.go\n\x00",
			fc("a.go", "content", "z.go", "other"), false},
		{"conflicts without messages", tree + "\x00" + all("b.go"), fc("b.go", "other"), false},
		{"odd file names", tree + "\x00" + all("dir/a b.go") + all("new\nline") + all("tab\there") + "\x00",
			fc("dir/a b.go", "other", "new\nline", "other", "tab\there", "other"), false},
		{"sha256 tree", strings.Repeat("b", 64) + "\x00" + all("x") + "\x00", fc("x", "other"), false},
		{"unknown conflict type", tree + "\x00" + all("x") + "\x001\x00x\x00CONFLICT (something new)\x00msg\n\x00", fc("x", "other"), false},
		{"messages for files not in the list are ignored", tree + "\x00" + all("x") + "\x001\x00y\x00CONFLICT (binary)\x00msg\n\x00", fc("x", "other"), false},
		{"truncated messages are ignored", tree + "\x00" + all("x") + "\x003\x00x\x00", fc("x", "other"), false},
		{"a side with no file", tree + "\x00" + stage("1", "m") + stage("2", "m") + "\x00",
			[]FileConflict{{Path: "m", Type: ConflictOther, Base: Entry{"100644", blob("1")}, A: Entry{"100644", blob("2")}}}, false},
		{"name-only output", tree + "\x00a.go\x00\x00", nil, true},
		{"bad stage", tree + "\x00100644 " + blob("1") + " 4\tx\x00\x00", nil, true},
		{"no tab", tree + "\x00100644 " + blob("1") + " 1 x\x00\x00", nil, true},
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
				t.Fatalf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// realOutput is what git 2.53 printed for two branches, a and b, that
// conflict in every common way (captured with `merge-tree --write-tree -z
// a b`).
const realOutput = "cf0db00816abdcc6a4fb9bbd860b3a95af380572\x00" +
	"100644 7ef16eeea36492ca96cad7574fe09ac216389794 2\taddadd.txt\x00" +
	"100644 cc4e79ecb6b4f8e884324cf1230a0019f1166260 3\taddadd.txt\x00" +
	"100644 1a41d47fb3184490e2cedb661a9c8f5b098d9f13 1\tbin.dat\x00" +
	"100644 2bedd18e292d205cc610244244798acc9b5f1682 2\tbin.dat\x00" +
	"100644 6ecba062a15c57a47368f72e649630ea107ca915 3\tbin.dat\x00" +
	"100644 4cb29ea38f70d7c61b2a3a25b02e3bdf44905402 1\tcontent.txt\x00" +
	"100644 dcd2394e83619868e2261d983c2fbc843b734877 2\tcontent.txt\x00" +
	"100644 4d2e4603186e4eaad0cb576ba113c76a49a4beac 3\tcontent.txt\x00" +
	"100644 6a69f92020f5df77af6e8813ff1232493383b708 1\tfd~b\x00" +
	"100644 2691daa7f4d4343adae81d2bf3dab02288edee93 3\tfd~b\x00" +
	"100644 587be6b4c3f93f93c489c0111bba5596147a26cb 1\tmoddel.txt\x00" +
	"100644 9d81b78e3f702c45db027816971bd7d9c3e8a827 2\tmoddel.txt\x00" +
	"100644 6f349d04af8e917d929584020ba2a094695a4ee4 1\trendel-a.txt\x00" +
	"100644 6f349d04af8e917d929584020ba2a094695a4ee4 2\trendel-a.txt\x00" +
	"100644 82ec0f4a47b45fde5f56556bbbd44893b7a4861d 2\trenren-a.txt\x00" +
	"100644 82ec0f4a47b45fde5f56556bbbd44893b7a4861d 3\trenren-b.txt\x00" +
	"100644 82ec0f4a47b45fde5f56556bbbd44893b7a4861d 1\trenren.txt\x00" +
	"120000 1de565933b05f74c75ff9a6520af5f9f8a5a2f1d 2\ttyp\x00" +
	"100644 718f4d2ff533cf8ead8d3556cf43912bd245fbc4 1\ttyp~b\x00" +
	"100644 e6fa545f456b5a060f19e93b653758f55e4a5e49 3\ttyp~b\x00" +
	"\x00" +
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
	e := func(mode, blob string) Entry { return Entry{Mode: mode, Blob: blob} }
	want := []FileConflict{
		{"addadd.txt", ConflictAddAdd, Entry{}, e("100644", "7ef16eeea36492ca96cad7574fe09ac216389794"), e("100644", "cc4e79ecb6b4f8e884324cf1230a0019f1166260")},
		{"bin.dat", ConflictBinary, e("100644", "1a41d47fb3184490e2cedb661a9c8f5b098d9f13"), e("100644", "2bedd18e292d205cc610244244798acc9b5f1682"), e("100644", "6ecba062a15c57a47368f72e649630ea107ca915")},
		{"content.txt", ConflictContent, e("100644", "4cb29ea38f70d7c61b2a3a25b02e3bdf44905402"), e("100644", "dcd2394e83619868e2261d983c2fbc843b734877"), e("100644", "4d2e4603186e4eaad0cb576ba113c76a49a4beac")},
		{"fd~b", ConflictFileDirectory, e("100644", "6a69f92020f5df77af6e8813ff1232493383b708"), Entry{}, e("100644", "2691daa7f4d4343adae81d2bf3dab02288edee93")},
		{"moddel.txt", ConflictModifyDelete, e("100644", "587be6b4c3f93f93c489c0111bba5596147a26cb"), e("100644", "9d81b78e3f702c45db027816971bd7d9c3e8a827"), Entry{}},
		{"rendel-a.txt", ConflictRenameDelete, e("100644", "6f349d04af8e917d929584020ba2a094695a4ee4"), e("100644", "6f349d04af8e917d929584020ba2a094695a4ee4"), Entry{}},
		{"renren-a.txt", ConflictRenameRename, Entry{}, e("100644", "82ec0f4a47b45fde5f56556bbbd44893b7a4861d"), Entry{}},
		{"renren-b.txt", ConflictRenameRename, Entry{}, Entry{}, e("100644", "82ec0f4a47b45fde5f56556bbbd44893b7a4861d")},
		{"renren.txt", ConflictRenameRename, e("100644", "82ec0f4a47b45fde5f56556bbbd44893b7a4861d"), Entry{}, Entry{}},
		{"typ", ConflictFileType, Entry{}, e("120000", "1de565933b05f74c75ff9a6520af5f9f8a5a2f1d"), Entry{}},
		{"typ~b", ConflictFileType, e("100644", "718f4d2ff533cf8ead8d3556cf43912bd245fbc4"), Entry{}, e("100644", "e6fa545f456b5a060f19e93b653758f55e4a5e49")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}
