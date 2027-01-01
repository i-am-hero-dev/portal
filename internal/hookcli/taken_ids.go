package hookcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Two files of a session hold ids of iamhero messages, one in a line: those that it got, and
// those with nothing left to say at the end of a turn. The Stop hook and the detached child
// write at the same time, so both files are only added to.

func gotFile(cfg Config, session string) string {
	return filepath.Join(cfg.StateDir, "iamhero-got-"+safeName(session)+".ids")
}

func settledFile(cfg Config, session string) string {
	return filepath.Join(cfg.StateDir, "iamhero-taken-"+safeName(session)+".ids")
}

func readIDs(path string) []string {
	b, err := os.ReadFile(path) //nolint:gosec // our own state file
	if err != nil {
		return nil
	}
	return strings.Fields(string(b))
}

// addIDs adds those that are not in the file. When it cannot be written, the end of the
// transcript still tells of the newest messages.
func addIDs(path string, ids []string) {
	have := readIDs(path)
	fresh := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(have, id) })
	if len(fresh) == 0 {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // our own state file
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(strings.Join(fresh, "\n") + "\n") // see above
}

// pendingIDs are the messages of the session that may still be an assignment nobody took. The
// child may not have noted those of this turn yet: they come from the transcript. It writes
// the ids before its position, so the position is read first: what is before it is noted, or
// was there before its first scan.
func pendingIDs(cfg Config, session, transcript string) []string {
	off := readOffset(offsetFile(cfg, session))
	ids := append(readIDs(gotFile(cfg, session)), unreadIDs(transcript, off)...)
	settled := readIDs(settledFile(cfg, session))
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Compact(ids), func(id string) bool { return slices.Contains(settled, id) })
}

// pendingMaxRead is the most of a transcript that a stop waits for: its newest part.
const pendingMaxRead = 64 << 20

// unreadIDs are the messages received after off, the position of the child (-1: none), and
// those of the last seenFirstTail bytes, all of them: the newest matter most. It leaves the
// position to the child.
func unreadIDs(transcript string, off int64) (ids []string) {
	st, err := os.Stat(transcript)
	if err != nil {
		return nil
	}
	size := st.Size()
	if off > size {
		off = 0 // the file was written anew
	}
	off = max(0, min(off, size-seenFirstTail), size-pendingMaxRead)
	for off < size {
		more, next, ok := scanSeen(transcript, off)
		if !ok || next == off { // the last line is not whole yet
			return ids
		}
		ids = append(ids, more...)
		off = next
	}
	return ids
}
