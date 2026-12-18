package sessionrelay

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"iamhero.dev/internal/sessionchannel"
	"iamhero.dev/pkg/utc"
)

// Poll intervals: a message reaches an idle session within a few seconds;
// after a hub failure we wait longer so an outage is not a request storm.
const (
	pollEvery   = 3 * time.Second
	pollBackoff = 15 * time.Second
)

// MarkerPrefix tags every delivered message with its hub id. The text
// lands in the session's transcript when the model receives it, which is
// how the hook later confirms the message was read.
const MarkerPrefix = "hero-msg:"

// Relay delivers the hub's messages to the live sessions in Dir.
type Relay struct {
	Hub *Hub
	// Dir is ~/.claude/sessions.
	Dir string
	// RunnerID names this process in its leases (host + pid).
	RunnerID string
	Logf     func(string, ...any)
	// Alive, Push and Every are replaced in tests.
	Alive func(pid int) bool
	Push  func(t sessionchannel.SocketTarget, text string) error
	Every time.Duration
	// Codex serves the threads open in Codex TUIs; nil leaves Codex out.
	Codex *CodexLink
	// Pi serves Pi sessions with the iamhero extension; nil leaves Pi out.
	Pi *PiLink

	// OutboxPath is the file of answers not yet taken by the hub (see
	// outbox.go); "" keeps them in memory only.
	OutboxPath string
	// OutboxEvery is the retry period of unsent answers; 0 means 15 s.
	OutboxEvery time.Duration

	// LeaseSafe is how long after a lease a message may still be written;
	// the hub frees a lease after 60 s, so a write later than this could
	// duplicate a message another runner already got. 0 means 45 s.
	LeaseSafe time.Duration

	boxOnce sync.Once
	outbox  *outbox

	mu       sync.Mutex
	sessions []Session
	// delivered: socket path → the session our last write there went to;
	// replies are accepted only for it (see route).
	delivered map[string]Session
	// pending: session id → messages written into it since its last answer
	// (see relay_replies.go).
	pending map[string][]pendingMsg
	from    string // our reply socket, "uds:…"; "" until it listens
	// peerPID finds the pid behind a reply connection; nil means the
	// kernel's answer. Replaced in tests.
	peerPID func(net.Conn) (int, error)
	// triedReplies: the reply socket is opened once; if that fails the
	// relay goes on without replies instead of retrying every poll.
	triedReplies bool
}

// Run polls until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	if r.Alive == nil {
		r.Alive = ProcessAlive
	}
	if r.Push == nil {
		r.Push = func(t sessionchannel.SocketTarget, text string) error { return t.Push(text) }
	}
	every := r.Every
	if every == 0 {
		every = pollEvery
	}
	go r.runOutbox(ctx)
	wait := time.Duration(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = every
		if err := r.Once(ctx); err != nil {
			r.Logf("session relay: %v", err)
			wait = pollBackoff
		}
	}
}

// Once scans the sessions, leases their messages, writes them and reports
// the outcomes.
func (r *Relay) Once(ctx context.Context) error {
	sessions := Discover(r.Dir, r.Alive)
	r.mu.Lock()
	r.sessions = sessions
	from, tried := r.from, r.triedReplies
	r.triedReplies = r.triedReplies || len(sessions) > 0
	r.mu.Unlock()
	threads := r.codexThreads(ctx)
	var pis []PiSession
	if r.Pi != nil {
		pis = r.Pi.sessions(ctx, r.Hub, r.Alive)
	}
	if len(sessions) == 0 && len(threads) == 0 && len(pis) == 0 {
		return nil
	}
	if !tried && len(sessions) > 0 {
		from = r.startReplies(ctx, sessions[0].Target.Path)
	}
	ids := make([]string, 0, len(sessions)+len(threads)+len(pis))
	byID := make(map[string]Session, len(sessions))
	for _, s := range sessions {
		if _, dup := byID[s.ID]; !dup {
			ids = append(ids, s.ID)
		}
		byID[s.ID] = s
	}
	for _, t := range threads {
		ids = append(ids, t.SessionID)
	}
	piByID := make(map[string]PiSession, len(pis))
	for _, p := range pis {
		ids = append(ids, p.SessionID)
		piByID[p.SessionID] = p
	}
	leasedAt := utc.Now()
	msgs, err := r.Hub.Lease(ctx, r.RunnerID, ids)
	if err != nil || len(msgs) == 0 {
		return err
	}
	return r.deliverAll(ctx, leasedAt, msgs, byID, piByID, from)
}

// startReplies opens our reply socket next to the sessions' sockets (that
// directory is short enough for a unix socket path) and returns its
// address; "" when it cannot listen yet (messages still go out, they then
// say a reply is not delivered).
func (r *Relay) startReplies(ctx context.Context, peer string) string {
	ready := make(chan struct{})
	done := make(chan struct{})
	l := &sessionchannel.ReplyListener{
		Path:    filepath.Join(filepath.Dir(peer), "iamhero-relay-"+strconv.Itoa(os.Getpid())+".sock"),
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
		r.mu.Lock()
		r.from = "uds:" + l.Path
		r.mu.Unlock()
		return "uds:" + l.Path
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return ""
}

// codexThreads lists the open Codex threads and announces them to the hub,
// when the Codex channel is on for this machine.
func (r *Relay) codexThreads(ctx context.Context) []CodexThread {
	if r.Codex == nil {
		return nil
	}
	if !r.Codex.On() {
		// Turned off: an empty list ends the sessions announced before.
		r.Codex.register(ctx, r.Hub, nil, utc.Now())
		return nil
	}
	ts := r.Codex.threads(ctx)
	r.Codex.register(ctx, r.Hub, ts, utc.Now())
	return ts
}
