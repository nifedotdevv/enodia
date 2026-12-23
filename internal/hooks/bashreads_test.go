package hooks

import (
	"slices"
	"testing"
)

// TestBashReads: the files common read commands read, and the commands
// the hook leaves out.
func TestBashReads(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"cat src/a.js", []string{"src/a.js"}},
		{"cat -n src/a.js src/b.js", []string{"src/a.js", "src/b.js"}},
		{"/bin/cat a", []string{"a"}},
		{"LC_ALL=C cat a", []string{"a"}},
		{"cat 'my file.txt' \"other file\"", []string{"my file.txt", "other file"}},
		{`cat my\ file`, []string{"my file"}},
		{"cat a a", []string{"a"}},
		{"cat -", nil},
		{"head -n 20 a.go", []string{"a.go"}},
		{"head -n20 a.go", []string{"a.go"}},
		{"head -20 a.go b.go", []string{"a.go", "b.go"}},
		{"tail --lines 5 a", []string{"a"}},
		{"tail --lines=5 -f log.txt", []string{"log.txt"}},
		{"less -N +G file", []string{"file"}},
		{"grep -n Button src/hero.js src/pricing.js", []string{"src/hero.js", "src/pricing.js"}},
		{"grep -rn 'export default' src/sections", []string{"src/sections"}},
		{"grep -A3 -e foo -e bar a.go", []string{"a.go"}},
		{"grep -nA 3 foo a.go", []string{"a.go"}},
		{"grep --include=*.go -r foo .", []string{"."}},
		{"grep --context 2 foo a.go", []string{"a.go"}},
		{"grep -- -v a.go", []string{"a.go"}},
		{"sed -n '1,20p' a.go", []string{"a.go"}},
		{"sed -n -e 1p -e 3p a.go b.go", []string{"a.go", "b.go"}},
		{"sed -ne 5p a", []string{"a"}},
		{"sed --quiet 1p a", []string{"a"}},
		{"sed 's/a/b/' a.go", nil},         // prints the whole file, edited: not a read we tell
		{"sed -n -i 's/a/b/p' a.go", nil},  // a write
		{"sed -i.bak -n 1p a.go", nil},     // a write
		{"sed --in-place -n 1p a.go", nil}, // a write
		{"cd src && cat a.js", []string{"src/a.js"}},
		{"cd /abs/dir; cat a.js ../b.js", []string{"/abs/dir/a.js", "/abs/b.js"}},
		{"cd src; cd sections; head hero.js", []string{"src/sections/hero.js"}},
		{"cd; cat a", nil},
		{"cd $HOME && cat a /etc/hosts", []string{"/etc/hosts"}},
		{"cat a | grep foo", []string{"a"}},
		{"cat a || cat b; cat c & cat d", []string{"a", "b", "c", "d"}},
		{"cat a\ncat b", []string{"a", "b"}},
		{"wc -l < data.csv", []string{"data.csv"}},
		{"cat a > b", []string{"a"}},
		{"cat a >> b 2>&1", []string{"a"}},
		{"cat a 2>/dev/null", []string{"a"}},
		{"cat file2>out", []string{"file2"}},
		{"cat src/*.js", nil},
		{"cat $FILE", nil},
		{`cat "$DIR/a"`, nil},
		{"cat ~/notes", nil},
		{"cat $(ls)", nil},
		{"cat `ls`", nil},
		{"(cat a)", nil},
		{"{ cat a; }", nil},
		{"cat a # and b", []string{"a"}},
		{"cat <<EOF\ncat secret\nEOF", nil},
		{"cat a; cat <<EOF\ncat b\nEOF", []string{"a"}},
		{"cat 'unclosed", nil},
		{"awk '{print}' a", nil},
		{"git show HEAD:a.go", nil},
		{"xargs cat < list", []string{"list"}},
		{"find . -name a -exec cat {} +", nil},
		{"echo cat a", nil},
		{"grep $PAT a.go", []string{"a.go"}},
		{"cat 1 2 3 4 5 6 7 8 9 10", []string{"1", "2", "3", "4", "5", "6", "7", "8"}},
		{"", nil},
	}
	for _, c := range cases {
		if got := BashReads(c.cmd); !slices.Equal(got, c.want) {
			t.Errorf("BashReads(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}
