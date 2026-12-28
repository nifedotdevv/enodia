package mergedriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nifedotdevv/enodia/internal/gitx"
)

// Exit codes of the driver. git reads 0 as merged and 1 as a conflict; the
// configured command (see Command) reads anything else as a driver that
// failed, and merges the files with git alone.
const (
	ExitMerged   = 0
	ExitConflict = 1
	ExitFailed   = 2
)

// algorithm is the diff git's own merge (ort) uses; merge-file's default
// differs.
const algorithm = "--diff-algorithm=histogram"

// timeout bounds each git call: the driver runs inside the user's merge,
// where a large file may take a while.
const timeout = time.Minute

// Command is the merge.enodia.driver line that runs exe. git runs it in a
// shell, in the folder holding its temp files. If exe is missing or fails,
// git's own text merge runs instead: without that, the conflict git reports
// would hold our side only, with no markers, and the other side's lines
// would be lost when it was added.
func Command(exe string) string {
	return quote(exe) + " merge-driver %O %A %B %L %P %S %X %Y; s=$?; [ $s -le 1 ] && exit $s; " +
		"git merge-file " + algorithm + " --marker-size=%L -L %X -L %S -L %Y %A %O %B"
}

// quote quotes s for the shell git runs the driver in.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Run is `enodia merge-driver %O %A %B %L %P %S %X %Y`: it merges ours and
// theirs over base and writes the result to ours, the only file it writes,
// once. A clean merge is git's own. A conflict whose sides only added lines
// (see Additive) keeps both, and says so on stderr; any other is left with
// git's markers.
func Run(ctx context.Context, git *gitx.Git, dir string, args []string, stderr io.Writer) int {
	code, err := run(ctx, git, dir, args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "enodia: merge driver: %v; git merges the file alone\n", err)
		return ExitFailed
	}
	return code
}

func run(ctx context.Context, git *gitx.Git, dir string, args []string, stderr io.Writer) (int, error) {
	if len(args) != 8 {
		return 0, errors.New("want the arguments %O %A %B %L %P %S %X %Y")
	}
	base, ours, theirs := args[0], args[1], args[2]
	size, err := strconv.Atoi(args[3])
	if err != nil || size < 1 {
		return 0, fmt.Errorf("marker size %q", args[3])
	}
	v := Version{Path: args[4]}
	for _, f := range []struct {
		name string
		into *[]byte
	}{{base, &v.Base}, {ours, &v.Ours}, {theirs, &v.Theirs}} {
		if *f.into, err = os.ReadFile(in(dir, f.name)); err != nil {
			return 0, err
		}
	}
	if isBinary(v.Base) || isBinary(v.Ours) || isBinary(v.Theirs) {
		// git's own answer for a binary conflict: keep ours.
		if bytes.Equal(v.Ours, v.Theirs) {
			return ExitMerged, nil
		}
		return ExitConflict, nil
	}

	normal, conflicts, err := mergeFile(ctx, git, dir, ours, base, theirs,
		"--marker-size="+args[3], "-L", args[6], "-L", args[5], "-L", args[7])
	if err != nil {
		return 0, err
	}
	out, code := normal, ExitMerged
	if conflicts {
		code = ExitConflict
		combined, hunks, err := combine(ctx, git, dir, ours, base, theirs, v)
		if err != nil {
			return 0, err
		}
		if hunks > 0 {
			out, code = combined, ExitMerged
			defer func() {
				unit := "hunks"
				if hunks == 1 {
					unit = "hunk"
				}
				fmt.Fprintf(stderr, "enodia: combined both sides' additions in %s (%d %s); review it\n", shown(v.Path), hunks, unit)
			}()
		}
	}
	if err := os.WriteFile(in(dir, ours), out, 0o600); err != nil {
		return 0, err
	}
	return code, nil
}

// combine returns the file with each conflict's two sides kept, and how many
// conflicts that was: 0 if v may not be combined.
func combine(ctx context.Context, git *gitx.Git, dir, ours, base, theirs string, v Version) ([]byte, int, error) {
	generated, err := Generated(ctx, git, dir, v.Path)
	if err != nil {
		return nil, 0, err
	}
	v.Generated = generated
	if !Additive(v) || hasMarker(v.Base) || hasMarker(v.Ours) || hasMarker(v.Theirs) {
		return nil, 0, nil
	}
	merged, _, err := mergeFile(ctx, git, dir, ours, base, theirs, "--diff3", "--marker-size="+strconv.Itoa(markerSize))
	if err != nil {
		return nil, 0, err
	}
	out, hunks, ok := combineHunks(merged)
	if !ok {
		return nil, 0, nil
	}
	return out, hunks, nil
}

// mergeFile runs git's text merge to stdout; conflicts reports that it has
// conflicts, which git says with their number as the exit code.
func mergeFile(ctx context.Context, git *gitx.Git, dir, ours, base, theirs string, opts ...string) (out []byte, conflicts bool, err error) {
	args := append([]string{"merge-file", "-p", algorithm}, opts...)
	out, err = git.RunWith(ctx, dir, gitx.Opts{Timeout: timeout}, append(args, ours, base, theirs)...)
	var gitErr *gitx.Error
	if errors.As(err, &gitErr) && gitErr.ExitCode >= 1 && gitErr.ExitCode <= 127 {
		return out, true, nil
	}
	return out, false, err
}

// Generated reports whether path has the linguist-generated attribute.
func Generated(ctx context.Context, git *gitx.Git, dir, path string) (bool, error) {
	out, err := git.Run(ctx, dir, "check-attr", "-z", "linguist-generated", "--", path)
	if err != nil {
		return false, err
	}
	fields := strings.Split(string(out), "\x00")
	if len(fields) < 3 {
		return false, fmt.Errorf("check-attr answered %q", out)
	}
	return fields[2] == "set" || fields[2] == "true", nil
}

func in(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

// shown is a path as printed: quoted if it holds anything that could be
// taken for more than a path.
func shown(path string) string {
	if q := strconv.Quote(path); q != `"`+path+`"` {
		return q
	}
	return path
}

// Installed returns the binary a merge.enodia.driver line runs, if Command
// made it.
func Installed(command string) (exe string, ok bool) {
	quoted, _, ok := strings.Cut(command, " merge-driver %O ")
	if !ok || len(quoted) < 2 {
		return "", false
	}
	exe = strings.ReplaceAll(quoted[1:len(quoted)-1], `'\''`, "'")
	return exe, Command(exe) == command
}
