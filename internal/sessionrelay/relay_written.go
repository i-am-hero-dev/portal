package sessionrelay

import (
	"time"

	"iamhero.dev/pkg/utc"
)

// The hub hands a message out again when it did not learn what became of it:
// the runner stopped, or the hub was away, between the write and the settle.
// Writing it again would do the work twice. So a message is remembered from just
// before its write, as uncertain, until the hub has recorded its outcome,
// whether or not its answer came. Only a write that surely failed is forgotten.

// writtenFor is as long as the hub keeps, and can hand out, a message.
const writtenFor = 30 * 24 * time.Hour

// writtenMsg is a message that reached its session, or may have.
type writtenMsg struct {
	Outcome string    `json:"outcome"` // Delivered or Uncertain
	At      time.Time `json:"at"`
}

func (r *Relay) noteWritten(msgID, outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noteWrittenLocked(msgID, outcome)
	r.saveStateLocked()
}

func (r *Relay) noteWrittenLocked(msgID, outcome string) {
	if r.state.Written == nil {
		r.state.Written = map[string]writtenMsg{}
	}
	now := utc.Now()
	for id, w := range r.state.Written {
		if now.Sub(w.At) > writtenFor {
			delete(r.state.Written, id)
		}
	}
	r.state.Written[msgID] = writtenMsg{Outcome: outcome, At: now}
}

// writtenAs returns the outcome of an earlier write of the message.
func (r *Relay) writtenAs(msgID string) (outcome string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w, ok := r.state.Written[msgID]
	return w.Outcome, ok
}

// forgetWritten drops the messages whose outcome the hub has recorded: it does
// not hand them out any more.
func (r *Relay) forgetWritten(msgIDs []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	for _, id := range msgIDs {
		if _, ok := r.state.Written[id]; ok {
			delete(r.state.Written, id)
			changed = true
		}
	}
	if changed {
		r.saveStateLocked()
	}
}
