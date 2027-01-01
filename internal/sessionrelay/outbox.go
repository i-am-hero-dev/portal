package sessionrelay

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"iamhero.dev/pkg/utc"
)

// A session's final answer is the one thing the owner cannot ask the model
// to say again (the request already ran). So an answer is written to a
// small file before it is posted and removed only after the hub took it;
// a hub outage or a runner restart in between leaves it there and the
// relay posts it again. The hub keeps one reply per reply_id, so a repeat
// of a post whose response was lost stores nothing new.

// outboxGiveUp is how long an unsent answer is kept trying; after that it
// is dropped with a log line (the hub forgot the session, or was gone for
// a day).
const outboxGiveUp = 24 * time.Hour

// outboxEntry is one answer waiting for the hub.
type outboxEntry struct {
	ReplyID   string    `json:"reply_id"`
	SessionID string    `json:"session_id"`
	InReplyTo string    `json:"in_reply_to,omitempty"`
	Text      string    `json:"text"`
	Created   time.Time `json:"created"`
}

// OutboxPath is the file of unsent answers, next to the runner's other
// state.
func OutboxPath(home string) string {
	return filepath.Join(home, ".config", "iamhero", "relay-outbox.jsonl")
}

// replyIDFor names an answer. When it answers a known message the id is
// derived from the session and that message, so every attempt, also after a
// restart, repeats the same id and the hub stores it once; otherwise it is
// random (there is no request to tie it to).
func replyIDFor(sessionID, inReplyTo string) string {
	if inReplyTo != "" {
		sum := sha256.Sum256([]byte(sessionID + "\x00" + inReplyTo))
		return "r-" + hex.EncodeToString(sum[:16])
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// No randomness is not worth losing the answer over: fall back to
		// the clock, still unique enough per runner.
		return fmt.Sprintf("t-%x", utc.Now().UnixNano())
	}
	return "r-" + hex.EncodeToString(b[:])
}

// outbox is the in-memory list of unsent answers backed by a jsonl file.
// An empty path keeps it in memory only (tests, no home dir).
type outbox struct {
	path    string
	mu      sync.Mutex
	entries []outboxEntry
	busy    map[string]bool // reply ids being posted right now
}

// loadOutbox reads the file; a line that does not parse is skipped, the
// others are kept.
func loadOutbox(path string) *outbox {
	o := &outbox{path: path, busy: map[string]bool{}}
	o.entries = readOutbox(path)
	return o
}

// readOutbox returns the entries of the file ("" or a missing file: none).
func readOutbox(path string) []outboxEntry {
	if path == "" {
		return nil
	}
	f, err := os.Open(path) //nolint:gosec // our own state file
	if err != nil {
		return nil
	}
	defer f.Close() //nolint:errcheck // read only
	var out []outboxEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e outboxEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.ReplyID != "" && e.SessionID != "" {
			out = append(out, e)
		}
	}
	return out
}

// OutboxStatus is for `iamhero doctor`: how many answers wait and how old
// the oldest is.
func OutboxStatus(path string, now time.Time) (n int, oldest time.Duration) {
	es := readOutbox(path)
	for _, e := range es {
		if age := now.Sub(e.Created); age > oldest {
			oldest = age
		}
	}
	return len(es), oldest
}

// add stores the entry (once per reply id) and writes the file.
func (o *outbox) add(e outboxEntry) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, x := range o.entries {
		if x.ReplyID == e.ReplyID {
			return nil
		}
	}
	o.entries = append(o.entries, e)
	return o.saveLocked()
}

// remove drops the entry after the hub took it.
func (o *outbox) remove(replyID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	kept := o.entries[:0:0]
	for _, x := range o.entries {
		if x.ReplyID != replyID {
			kept = append(kept, x)
		}
	}
	o.entries = kept
	return o.saveLocked()
}

// snapshot copies the waiting entries.
func (o *outbox) snapshot() []outboxEntry {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]outboxEntry(nil), o.entries...)
}

// begin claims an entry for one posting attempt, so the retry loop and the
// first attempt never post the same answer at the same moment.
func (o *outbox) begin(replyID string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.busy[replyID] {
		return false
	}
	o.busy[replyID] = true
	return true
}

func (o *outbox) end(replyID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.busy, replyID)
}

// saveLocked rewrites the whole file through a temp file and a rename, so a
// crash leaves the old or the new list, never half of one. The list is
// short (answers waiting for a hub), so a rewrite is cheap. Answers can
// hold the owner's work, hence 0600.
func (o *outbox) saveLocked() error {
	if o.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(o.path), 0o700); err != nil {
		return fmt.Errorf("outbox dir: %w", err)
	}
	tmp := o.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // our own state file
	if err != nil {
		return fmt.Errorf("outbox write: %w", err)
	}
	enc := json.NewEncoder(f)
	for _, e := range o.entries {
		if err = enc.Encode(e); err != nil {
			break
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("outbox write: %w", err)
	}
	if err = os.Rename(tmp, o.path); err != nil {
		return fmt.Errorf("outbox replace: %w", err)
	}
	return nil
}
