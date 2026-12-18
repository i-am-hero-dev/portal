package sessionrelay

import "sync"

// codexWatches remembers whose message started or joined each running
// turn that we watch. The final answer of a turn goes back to the sender
// whose message it answers, so a turn must never carry two senders'
// messages: both watchers would read the same final answer and the second
// sender would get text meant for the first.
type codexWatches struct {
	mu    sync.Mutex
	owner map[string]string // turn id → sender key
}

// senderOf names who sent a leased message: the sending session, or the
// owner (Sessions page, task comment) when no session is named.
func senderOf(m Leased) string {
	if m.FromSession != "" {
		return "session:" + m.FromSession
	}
	return "owner"
}

// ownerOf returns who owns the watch of turn, if we watch it. A turn the
// person started in the TUI has no owner here.
func (w *codexWatches) ownerOf(turn string) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.owner[turn]
	return s, ok
}

func (w *codexWatches) add(turn, sender string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.owner == nil {
		w.owner = map[string]string{}
	}
	w.owner[turn] = sender
}

func (w *codexWatches) drop(turn string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.owner, turn)
}
