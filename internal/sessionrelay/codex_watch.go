package sessionrelay

import "iamhero.dev/pkg/utc"

// senderOf names who sent a leased message: the sending session, or the
// owner (Sessions page, task comment) when no session is named.
func senderOf(m Leased) string {
	if m.FromSession != "" {
		return "session:" + m.FromSession
	}
	return "owner"
}

// turnOwner returns whose message started or joined a turn whose answer is
// still awaited. The final answer of a turn goes back to the sender whose
// message it answers, so a turn must never carry two senders' messages. It
// holds also while the wait is broken: the answer will be read later. A turn
// the person started in the TUI has no owner here.
func (r *Relay) turnOwner(turn string) (sender string, known bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.state.Awaited {
		if a.Turn == turn {
			return a.Sender, true
		}
	}
	return "", false
}

// mayBeOthers: a message of another sender was to start a turn in the thread,
// and it is not known whether it did. A running turn may be that one. After
// unsureFor the message has most likely never arrived, and holds up nobody. msgID is
// the message about to be written, which can have such an entry of its own from
// a try that codex refused.
func (r *Relay) mayBeOthers(sessionID, msgID, sender string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, a := range r.state.Awaited {
		if id != msgID && a.SessionID == sessionID && a.Unsure && a.Turn == "" && a.Sender != sender && utc.Now().Sub(a.Since) < unsureFor {
			return true
		}
	}
	return false
}
