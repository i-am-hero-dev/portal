package sessionrelay

import (
	"regexp"
	"strconv"
	"strings"
)

// maxPending bounds the messages remembered per session; the hub only
// forwards answers to questions younger than two hours anyway.
const maxPending = 50

// pendingMsg is a message written into a Claude session that the session
// has not answered yet.
type pendingMsg struct {
	ID string `json:"id"`
	// From is the session that sent it, "" for the owner or a task message.
	From string `json:"from,omitempty"`
}

// markerID finds the hub id a model quotes from the "(hero-msg:<id>)" tail
// of the message it answers.
var markerID = regexp.MustCompile(regexp.QuoteMeta(MarkerPrefix) + `([0-9a-f]{24})`)

// route maps a reply frame to the session the answer is stored for. The
// frame's `from` is only a claim; the proof is the pid the kernel reports
// for the connection, which must be the process of the session whose socket
// the frame names. Only a socket we delivered to is accepted, and only
// while that socket still belongs to the session we delivered to: after
// /clear or a resume the same socket serves another conversation, whose
// words must not land on the old session's thread.
func (r *Relay) route(from string, peerPID int) (string, bool) {
	path, ok := strings.CutPrefix(from, "uds:")
	if !ok {
		return "", false
	}
	r.mu.Lock()
	d, known := r.state.Delivered[path]
	r.mu.Unlock()
	if !known {
		return "", false
	}
	if peerPID <= 0 || peerPID != d.PID {
		r.Logf("session relay: reply dropped: frame names %s (session %s) but was sent by pid %d, not %d", path, d.ID, peerPID, d.PID)
		return "", false
	}
	now, live := readSession(r.Dir, strconv.Itoa(d.PID)+".json", d.PID, r.Alive)
	if !live || now.Target.Path != path || now.ID != d.ID {
		r.Logf("session relay: reply from %s dropped: the socket no longer belongs to session %s", path, d.ID)
		return "", false
	}
	return d.ID, true
}

// noteDelivery remembers which session a write to this socket went to, and
// that the session now owes an answer to the message (from is the sending
// session, "" for the owner).
func (r *Relay) noteDelivery(s Session, msgID, from string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Delivered == nil {
		r.state.Delivered = map[string]deliveredTo{}
	}
	if r.state.Pending == nil {
		r.state.Pending = map[string][]pendingMsg{}
	}
	r.state.Delivered[s.Target.Path] = deliveredTo{ID: s.ID, PID: s.PID}
	p := append(append([]pendingMsg{}, r.state.Pending[s.ID]...), pendingMsg{ID: msgID, From: from})
	if len(p) > maxPending {
		p = p[len(p)-maxPending:]
	}
	r.state.Pending[s.ID] = p
	r.saveStateLocked()
}

// answerTo is the in_reply_to for a Claude answer. A Claude answer carries
// no message id, so the relay may name one only when it cannot be wrong:
//   - the text quotes a hero-msg id that is still pending → that one;
//   - exactly one message is pending → it;
//   - several are pending but all came from the same session → the newest.
//
// Otherwise it returns "" and the hub's own guard decides (owner only when
// several askers wait). Guessing "the last message" would send a late
// answer for A to C and bypass that guard.
func (r *Relay) answerTo(sessionID, text string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.saveStateLocked()
	p := r.state.Pending[sessionID]
	if m := markerID.FindStringSubmatch(text); m != nil {
		for i := range p {
			if p[i].ID == m[1] {
				// Only the answered one is settled: the others still wait.
				r.state.Pending[sessionID] = append(append([]pendingMsg{}, p[:i]...), p[i+1:]...)
				return m[1]
			}
		}
	}
	// Whatever the answer was for, it ends the wait for the messages
	// written so far; later ones start a new batch.
	delete(r.state.Pending, sessionID)
	if len(p) == 0 {
		return ""
	}
	last := p[len(p)-1]
	for _, m := range p {
		if m.From == "" || m.From != last.From {
			if len(p) == 1 {
				return last.ID
			}
			return ""
		}
	}
	return last.ID
}
