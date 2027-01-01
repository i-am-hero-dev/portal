package sessionrelay

import (
	"context"
	"slices"
	"time"
)

// The daemon restarts by itself (an update) under open terminals, which join it
// again one by one, some much later than others. So a thread missing from its
// list is closed only when something shows it: the daemon listed it on this
// same connection and goes on without it, or no Codex terminal that was
// there when the thread was last listed still runs. Until then the session is
// kept open; no time that passes ends it.

// codexGoneAfter is how long a thread may be missing without a word: messages
// wait in the queue meanwhile. After it the hub is told that the session cannot
// be reached, and the terminals are looked at.
const codexGoneAfter = 2 * time.Minute

// codexLetGo is how long the daemon goes on answering without a thread it had
// before that thread counts as closed: one that is stopping may let go of its
// threads just before it breaks the connection.
const codexLetGo = 10 * time.Second

// codexAway is the reason of a session that waits for its terminal.
const codexAway = "the Codex daemon on that machine went away and this session has not joined it again; if its terminal is open, restart Codex there"

// openThread is a thread that is not known to be closed.
type openThread struct {
	CodexThread
	seenAt time.Time // when the daemon last listed it
	// heldAt is a time of the hub (Hub.Now) at which the daemon still held it, the
	// last one known: what was claimed before is this session's.
	heldAt time.Time
}

// codexOpen remembers the threads until they are known to be closed.
type codexOpen struct {
	// known holds a thread from when the daemon held it until it is proved to be
	// closed after that; closed relies on it. By hub session id.
	known map[string]*openThread
	// held are the threads listed on the current connection, with the time of
	// the first answer that lacked them; zero while they are listed.
	held map[string]time.Time
	// looksAt is Hub.Now from before the present look.
	looksAt time.Time
	// proved are the threads that are proved to be closed, with their heldAt, until
	// the hub took the end or the thread is held again. Turning the channel off
	// proves nothing.
	proved map[string]time.Time
	looked time.Time // when the terminals were last looked at
	silent bool      // the daemon did not answer the last time
}

// note takes a list of the daemon and returns it with the known threads it
// holds (loaded) but gave no metadata for. Such a thread may have moved since,
// so a folder that is not served counts as not known.
func (o *codexOpen) note(ts []CodexThread, loaded []string, serves func(cwd string) bool, now time.Time) []CodexThread {
	if o.known == nil {
		o.known = map[string]*openThread{}
	}
	if o.held == nil {
		o.held = map[string]time.Time{}
	}
	listed := make(map[string]bool, len(loaded))
	for _, t := range ts {
		listed[t.SessionID] = true
	}
	for _, id := range loaded {
		if k := o.known[CodexPrefix+id]; k != nil && !listed[k.SessionID] {
			listed[k.SessionID] = true
			t := k.CodexThread
			t.Active, t.TurnID = false, "" // not known now
			if !serves(t.Cwd) {
				t.Cwd = ""
			}
			ts = append(ts, t)
		}
	}
	for _, t := range ts {
		heldAt := o.foundAt(t.SessionID)
		o.held[t.SessionID] = time.Time{}
		o.known[t.SessionID] = &openThread{CodexThread: t, seenAt: now, heldAt: heldAt}
		delete(o.proved, t.SessionID)
	}
	for sid, since := range o.held {
		switch {
		case listed[sid]:
		case since.IsZero():
			o.held[sid] = now
		case now.Sub(since) >= codexLetGo:
			o.close(sid)
			delete(o.held, sid)
		}
	}
	return ts
}

// away are the threads that are not listed now and not known to be closed.
func (o *codexOpen) away(ts []CodexThread) []openThread {
	listed := make(map[string]bool, len(ts))
	for _, t := range ts {
		listed[t.SessionID] = true
	}
	var out []openThread
	for sid, k := range o.known {
		if !listed[sid] {
			out = append(out, *k)
		}
	}
	return out
}

// dropClosed forgets the missing threads that no running terminal can hold: a
// terminal started after the thread was last listed is not the one that had it.
// Without an answer about the terminals nothing is forgotten.
func (o *codexOpen) dropClosed(ctx context.Context, away []openThread, terminals func(context.Context) ([]time.Duration, error), now time.Time) error {
	due := false
	for i := range away {
		due = due || now.Sub(away[i].seenAt) >= codexGoneAfter
	}
	if !due || now.Sub(o.looked) < announceEvery {
		return nil
	}
	o.looked = now
	ages, err := terminals(ctx)
	if err != nil {
		return err
	}
	for i := range away {
		missing := now.Sub(away[i].seenAt)
		held := missing < codexGoneAfter
		for _, age := range ages {
			held = held || age >= missing-time.Second // ages are whole seconds
		}
		if !held {
			o.close(away[i].SessionID)
		}
	}
	return nil
}

// openThreads lists the threads the daemon has now, and the ones that are
// missing but may still be open in a terminal. No daemon (Codex not running) is
// not an error: then every known thread is missing.
func (l *CodexLink) openThreads(ctx context.Context, r *Relay, now time.Time) (ts []CodexThread, away []openThread) {
	had := l.conn
	ts, loaded, err := l.list(ctx)
	if l.conn != had {
		l.open.held = nil // another daemon, perhaps: what the old one held says nothing
	}
	l.open.silent = err != nil
	if err == nil {
		l.reopen(r, loaded, now)
		ts = l.open.note(ts, loaded, l.serves, now)
	}
	if away = l.open.away(ts); len(away) > 0 {
		if err = l.open.dropClosed(ctx, away, l.terminals, now); err != nil {
			r.Logf("session relay: Codex terminals not listed, sessions stay open: %v", err)
		}
	}
	away = slices.DeleteFunc(l.open.away(ts), func(k openThread) bool { return !l.serves(k.Cwd) })
	ts = l.limit(ts)
	return ts, away
}

// reopen takes back the threads that counted as closed and that the daemon
// holds again, with what was known of them: their metadata may come later.
func (l *CodexLink) reopen(r *Relay, loaded []string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range loaded {
		sid := CodexPrefix + id
		if _, announced := l.ann.seen[sid]; !announced || l.open.known[sid] != nil {
			continue
		}
		t := r.state.Codex[sid].CodexThread
		t.ID, t.SessionID = id, sid // an older state file may have no data
		if l.open.known == nil {
			l.open.known = map[string]*openThread{}
		}
		l.open.known[sid] = &openThread{CodexThread: t, seenAt: now, heldAt: l.open.foundAt(sid)}
	}
}

// recall takes the threads the runner before this one served. One that was
// listed to the end counts as listed just now: nobody knows when it last was.
func (l *CodexLink) recall(r *Relay, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.open.known == nil {
		l.open.known = map[string]*openThread{}
	}
	for sid := range r.state.Codex {
		k := r.state.Codex[sid]
		l.ann.expect(sid)
		if k.Ended {
			if k.Proved {
				l.open.prove(sid, k.HeldAt)
			}
			continue // announced and not open: its end is told again
		}
		seen := k.AwaySince
		if seen.IsZero() {
			seen = now
		}
		l.open.known[sid] = &openThread{CodexThread: k.CodexThread, seenAt: seen, heldAt: k.HeldAt}
	}
}

// rememberCodex keeps the served and the announced threads for the next runner,
// and the closed ones whose end the hub does not know yet; the file is written
// when one came, went, moved to another folder or changed its state, and
// once a minute for heldAt.
func (r *Relay) rememberCodex(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.Codex
	next := make(map[string]keptThread, len(l.open.known))
	for sid, k := range l.open.known {
		if _, announced := l.ann.seen[sid]; !announced && !l.serves(k.Cwd) {
			continue
		}
		kept := keptThread{CodexThread: k.CodexThread, HeldAt: k.heldAt}
		kept.Active, kept.TurnID = false, ""
		if !k.seenAt.Equal(now) {
			kept.AwaySince = k.seenAt
		}
		next[sid] = kept
	}
	for sid := range l.ann.seen {
		if _, open := next[sid]; !open {
			at, proved := l.open.proved[sid]
			next[sid] = keptThread{CodexThread: r.state.Codex[sid].CodexThread, Ended: true, Proved: proved, HeldAt: at}
		}
	}
	same := len(next) == len(r.state.Codex)
	for sid := range next {
		was, had := r.state.Codex[sid]
		same = same && had && was.sameAs(next[sid])
	}
	if !same {
		r.state.Codex = next
		r.saveStateLocked()
	}
}
