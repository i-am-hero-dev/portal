package sessionrelay

import (
	"strings"
	"time"

	"iamhero.dev/pkg/utc"
)

// A Codex turn or a Pi run can take many minutes, and its answer comes back on
// the connection that brought the message. A runner restart ends that
// connection, not the turn. So every message whose answer is waited for is kept
// in the state file, and a wait that broke is taken up again by the next poll,
// of this relay or of the one after it.

// awaitedMsg is a message in a Codex thread or a Pi session whose answer is
// still to come.
type awaitedMsg struct {
	SessionID string `json:"session_id"`
	// Turn is the Codex turn the message went into; "" for Pi.
	Turn string `json:"turn,omitempty"`
	// Unsure: the write was not confirmed (yet). For Codex the turn is then
	// looked for in the thread's history: Turn is the running turn the message
	// was to join, "" when it was to start one.
	Unsure bool `json:"unsure,omitempty"`
	// Sender is who the answer goes back to (see senderOf).
	Sender string    `json:"sender"`
	Since  time.Time `json:"since"`

	id string // the hub's message id, the key in the file
}

// awaitAnswer remembers, in one write of the file, that the answer to m is
// waited for by the caller and what became of the message so far.
func (r *Relay) awaitAnswer(m Leased, turn, outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Awaited == nil {
		r.state.Awaited = map[string]awaitedMsg{}
	}
	r.state.Awaited[m.ID] = awaitedMsg{SessionID: m.SessionID, Turn: turn, Unsure: outcome == Uncertain, Sender: senderOf(m), Since: utc.Now()}
	r.watchLocked(m.ID)
	r.noteWrittenLocked(m.ID, outcome)
	r.saveStateLocked()
}

func (r *Relay) watchLocked(msgID string) {
	if r.watched == nil {
		r.watched = map[string]bool{}
	}
	r.watched[msgID] = true
}

// foundTurn records the turn that took a message whose write was not confirmed.
func (r *Relay) foundTurn(msgID, turn string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.state.Awaited[msgID]; ok {
		a.Turn, a.Unsure = turn, false
		r.state.Awaited[msgID] = a
		r.saveStateLocked()
	}
}

// endAwait forgets the message: its answer is in the outbox, or none will come.
func (r *Relay) endAwait(msgID string) {
	r.awaitPause.resumed(msgID)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.watched, msgID)
	delete(r.state.Awaited, msgID)
	r.saveStateLocked()
}

// breakAwait gives the message back: the wait broke, the answer may still come.
func (r *Relay) breakAwait(msgID string, err error) {
	pause := r.awaitPause.failed(msgID, utc.Now(), err)
	r.Logf("session relay: the wait for the answer to %s broke, next try in %s: %v", msgID, pause, err)
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.watched, msgID)
}

// takeBroken returns the messages nobody waits for now whose session id has the
// prefix and passes open. The caller waits for them from here on.
func (r *Relay) takeBroken(prefix string, open func(sessionID string) bool) []awaitedMsg {
	now := utc.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []awaitedMsg
	expired := false
	for id, a := range r.state.Awaited {
		if r.watched[id] {
			continue
		}
		if now.Sub(a.Since) > outboxGiveUp {
			delete(r.state.Awaited, id)
			expired = true
			continue
		}
		if !strings.HasPrefix(a.SessionID, prefix) || !open(a.SessionID) || r.awaitPause.paused(id, now) {
			continue
		}
		a.id = id
		r.watchLocked(id)
		out = append(out, a)
	}
	if expired {
		r.saveStateLocked()
	}
	return out
}
