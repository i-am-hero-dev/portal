package sessionrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"iamhero.dev/internal/sessionchannel"
)

// A session answers when its turn ends, often long after the message, and the
// runner restarts with every update in between. So what route and answerTo need
// lives in a small file: which session each socket was written to, which
// messages still wait for an answer, and the addresses those messages carry.
// The file only remembers. Who may answer is checked at the answer (see route).

// maxOldAddrs is how many reply addresses of earlier runs are still served.
const maxOldAddrs = 20

type relayState struct {
	// Delivered: socket path → the session our last write there went to.
	Delivered map[string]deliveredTo `json:"delivered"`
	// Pending: session id → messages written into it since its last answer.
	Pending map[string][]pendingMsg `json:"pending"`
	// Addrs are our reply socket paths, the newest last.
	Addrs []string `json:"addrs"`
	// Awaited: message id → a message in Codex or Pi whose answer is to come
	// (see relay_awaited.go).
	Awaited map[string]awaitedMsg `json:"awaited,omitempty"`
	// Written: message id → a message whose outcome the hub has not recorded
	// yet (see relay_written.go).
	Written map[string]writtenMsg `json:"written,omitempty"`
	// Codex: hub session id → a Codex thread not known to be closed (see
	// codex_open.go).
	Codex map[string]keptThread `json:"codex,omitempty"`
	// CodexTools is the hub build whose tools the open Codex threads were made to
	// read (see codex_tools.go).
	CodexTools string `json:"codex_tools,omitempty"`
}

// deliveredTo is the session behind a socket, without its token: the file must
// not hold keys.
type deliveredTo struct {
	ID  string `json:"id"`
	PID int    `json:"pid"`
}

// StatePath is the file of deliveries that may still be answered, next to the
// runner's other state.
func StatePath(home string) string {
	return filepath.Join(home, ".config", "iamhero", "relay-state.json")
}

// loadState reads what the runner before this one left; it is called once,
// before the reply socket opens. A file that cannot be used is an empty state:
// answers then work again after the next delivery.
func (r *Relay) loadState() {
	if r.StatePath == "" {
		return
	}
	b, err := os.ReadFile(r.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var st relayState
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	if err != nil {
		r.Logf("session relay: earlier deliveries not loaded: %v", err)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = st
}

// saveStateLocked forgets sessions whose process is gone and writes the file
// through a rename. A failure is logged only: the message is delivered, just
// its answer would not survive a restart.
func (r *Relay) saveStateLocked() {
	if r.StatePath == "" {
		return
	}
	known := map[string]bool{}
	for path, d := range r.state.Delivered {
		if r.Alive != nil && !r.Alive(d.PID) {
			delete(r.state.Delivered, path)
			continue
		}
		known[d.ID] = true
	}
	for id := range r.state.Pending {
		if !known[id] {
			delete(r.state.Pending, id)
		}
	}
	if err := writeState(r.StatePath, &r.state); err != nil {
		r.Logf("session relay: deliveries not saved, answers would be lost at a restart: %v", err)
	}
}

func writeState(path string, st *relayState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("encode relay state: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("relay state dir: %w", err)
	}
	if err = os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return fmt.Errorf("write relay state: %w", err)
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("replace relay state: %w", err)
	}
	return nil
}

func relaySocket(dir string, pid int) string {
	return filepath.Join(dir, "iamhero-relay-"+strconv.Itoa(pid)+".sock")
}

var relaySocketPID = regexp.MustCompile(`^iamhero-relay-([0-9]+)\.sock$`)

// oldAddrs are the addresses of earlier runs, the newest last: messages written
// before the restart carry them. Only a relay socket directly in dir counts, as
// the listener removes the file before it opens one.
func oldAddrs(addrs []string, dir, own string) []string {
	var out []string
	for _, a := range addrs {
		if a != own && a == filepath.Join(dir, filepath.Base(a)) && relaySocketPID.MatchString(filepath.Base(a)) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out[max(0, len(out)-maxOldAddrs):]
}

// inUse: the process named in the address runs, so it may be another runner's.
func inUse(addr string, alive func(int) bool) bool {
	m := relaySocketPID.FindStringSubmatch(filepath.Base(addr))
	if m == nil {
		return true
	}
	pid, err := strconv.Atoi(m[1])
	return err != nil || alive(pid)
}

// startReplies opens our reply socket next to the sessions' sockets (that
// directory is short enough for a unix socket path) and returns its
// address; "" when it cannot listen yet (messages still go out, they then
// say a reply is not delivered). It also serves the addresses of earlier runs.
func (r *Relay) startReplies(ctx context.Context, peer string) string {
	dir := filepath.Dir(peer)
	path := relaySocket(dir, os.Getpid())
	r.mu.Lock()
	old := oldAddrs(r.state.Addrs, dir, path)
	r.mu.Unlock()
	// One after another: Run changes the umask of the whole process while it
	// opens its socket.
	for _, a := range old {
		if !inUse(a, ProcessAlive) {
			r.listen(ctx, a)
		}
	}
	if !r.listen(ctx, path) {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.from = "uds:" + path
	old = append(old, path)
	r.state.Addrs = old
	r.saveStateLocked()
	return r.from
}

// listen serves replies on path until ctx ends; false when it did not open.
func (r *Relay) listen(ctx context.Context, path string) bool {
	ready := make(chan struct{})
	done := make(chan struct{})
	l := &sessionchannel.ReplyListener{
		Path:    path,
		Logf:    r.Logf,
		Ready:   ready,
		Route:   r.route,
		PeerPID: r.peerPID,
		PostTo: func(ctx context.Context, sid, text string) error {
			// The answer names the message it is for only when that is
			// certain (see answerTo); otherwise the hub decides.
			return r.sendReply(ctx, sid, text, r.answerTo(sid, text))
		},
	}
	go func() {
		defer close(done)
		if err := l.Run(ctx); err != nil {
			r.Logf("session relay: replies off: %v", err)
		}
	}()
	select {
	case <-ready:
		return true
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return false
}
