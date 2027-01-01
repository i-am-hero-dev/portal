package sessionrelay

import (
	"context"
	"maps"
	"slices"
	"time"
)

// remember keeps the processes of every announced session: one may be open in two.
func (l *PiLink) remember(found []PiSession, alive func(int) bool) {
	next := map[string][]int{}
	for sid := range l.ann.seen {
		for _, pid := range l.pids[sid] {
			if mayHold(pid, found, alive) {
				next[sid] = append(next[sid], pid)
			}
		}
	}
	for i := range found {
		sid := found[i].SessionID
		if _, announced := l.ann.seen[sid]; announced && !slices.Contains(next[sid], found[i].PID) {
			next[sid] = append(next[sid], found[i].PID)
		}
	}
	for sid := range l.ann.seen {
		if len(next[sid]) == 0 { // closed, and the hub did not take its end yet
			next[sid] = l.pids[sid]
		}
	}
	l.pids = next
	maps.DeleteFunc(l.heldAt, func(sid string, _ time.Time) bool {
		_, untold := l.ann.seen[sid]
		return !untold
	})
}

// mayHold: the process runs and shows no session, so it may be reloading.
func mayHold(pid int, found []PiSession, alive func(int) bool) bool {
	return alive(pid) && !slices.ContainsFunc(found, func(s PiSession) bool { return s.PID == pid })
}

// tellEnds ends the announced sessions that are not served any more. found are all
// sessions of this machine at that moment, served or not.
//
// Pi takes the file of its session away and writes it again when it reloads the
// extension (after an update). So a session without its file is closed only when
// its process is gone or has another session; until then nothing is told, however
// long it takes.
func (l *PiLink) tellEnds(ctx context.Context, hub *Hub, missing []string, found []PiSession, alive func(int) bool, looksAt time.Time) {
	isOpen := func(sid string) bool {
		return slices.ContainsFunc(found, func(s PiSession) bool { return s.SessionID == sid })
	}
	mayBeOpen := func(sid string) bool {
		return !isOpen(sid) && slices.ContainsFunc(l.pids[sid], func(pid int) bool { return mayHold(pid, found, alive) })
	}
	// Otherwise its folder is not allowed any more, or nothing is known of it.
	proved := func(sid string) bool { return !isOpen(sid) && len(l.pids[sid]) > 0 }

	missing = slices.DeleteFunc(missing, mayBeOpen)
	closedAt := map[string]time.Time{}
	for _, sid := range missing {
		if at := l.heldAt[sid]; proved(sid) && !at.IsZero() {
			closedAt[sid] = at
		}
	}
	l.ann.end(ctx, hub, missing, closedAt, looksAt)
}

// hold notes that the sessions were open at a look that began after looksAt, a time
// of the hub: what was claimed before is theirs. A later claim may be of a process
// that opened the session again and that no look has found.
func (l *PiLink) hold(found []PiSession, looksAt time.Time) {
	if looksAt.IsZero() {
		return
	}
	if l.heldAt == nil {
		l.heldAt = map[string]time.Time{}
	}
	for i := range found {
		l.heldAt[found[i].SessionID] = looksAt
	}
}
