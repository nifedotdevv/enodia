package daemon

import (
	"os"
	"time"
)

// What each session agent has read. A Write that replaces a file a
// sibling sharing the folder changed since the writer last read it would
// lose the sibling's work; Claude Code's own check does not catch a Write
// of a file the agent never read (it did not exist when the agent looked).
// To tell, the daemon keeps, per agent and file, the version (size and
// modification time) it saw when the agent last read the file, or wrote
// it: an agent knows what it wrote. Read from the file system on the
// request path; never git.

// fileVersion tells two versions of a file apart without reading it.
type fileVersion struct {
	size int64
	mod  time.Time
}

// readMark is the version an agent last read (or wrote) of a file, and when.
type readMark struct {
	ver fileVersion
	at  time.Time
}

// statVersion returns the version of the regular file at path, or false.
func statVersion(path string) (fileVersion, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return fileVersion{}, false
	}
	return fileVersion{size: fi.Size(), mod: fi.ModTime()}, true
}

// noteRead records that session's agent read (or wrote) the file at path,
// at version ver. The caller holds s.mu for writing.
func (s *store) noteRead(session, agent, path string, ver fileVersion, now time.Time) {
	if session == "" {
		return
	}
	folder, _ := s.folderOf(path)
	file, ok := within(folder, path)
	if folder == "" || !ok || file == "" {
		return
	}
	s.sub.reads[markKey{folder, file, hookID(session, agent)}] = readMark{ver: ver, at: now}
}

// dropReads forgets the reads of every agent whose ID drop accepts. The
// caller holds s.mu for writing.
func (s *store) dropReads(drop func(agent string) bool) {
	for k := range s.sub.reads {
		if drop(k.agent) {
			delete(s.sub.reads, k)
		}
	}
}
