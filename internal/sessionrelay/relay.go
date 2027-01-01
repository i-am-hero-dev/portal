package sessionrelay

import (
	"context"
	"net"
	"slices"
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

	// StatePath is the file of deliveries that may still be answered (see
	// relay_state.go); "" keeps them in memory only.
	StatePath string
	stateOnce sync.Once

	boxOnce sync.Once
	outbox  *outbox

	mu       sync.Mutex
	sessions []Session
	// state is what a reply is checked against; it outlives a restart (see
	// relay_state.go).
	state relayState
	// watched are the awaited messages somebody waits for right now, awaitPause
	// the ones whose wait broke lately (see relay_awaited.go).
	watched    map[string]bool
	awaitPause resumeBackoff
	from       string // our reply socket, "uds:…"; "" until it listens
	// peerPID finds the pid behind a reply connection; nil means the
	// kernel's answer. Replaced in tests.
	peerPID func(net.Conn) (int, error)
	// triedReplies: the reply socket is opened once; if that fails the
	// relay goes on without replies instead of retrying every poll.
	triedReplies bool
	timed        bool // the hub was asked for its time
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
			if r.Codex != nil {
				r.Codex.tools.looks.Wait() // it takes back what it changed in the user's config
			}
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
	r.stateOnce.Do(func() {
		r.loadState()
		if r.Codex != nil {
			r.Codex.recall(r, utc.Now())
		}
	})
	if !r.timed { // so that the first look has a time too, see Hub.Now
		_, err := r.Hub.Time(ctx)
		r.timed = err == nil
	}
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
		r.Pi.resumeAnswers(ctx, r, pis)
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

// tellCodex tells the hub what is open and what ended. What is to be told is
// written down first: a runner that stops before the hub took it leaves it to
// the next one.
func (r *Relay) tellCodex(ctx context.Context, ts []CodexThread, away []openThread, now time.Time) {
	r.rememberCodex(now)
	r.Codex.register(ctx, r.Hub, ts, away, now)
	r.rememberCodex(now)
}

// codexThreads lists the open Codex threads and announces them to the hub,
// when the Codex channel is on for this machine. It returns the threads
// whose messages may be leased now (see codex_backoff.go). A thread that
// takes no messages is still announced, with the reason: its terminal is open.
func (r *Relay) codexThreads(ctx context.Context) []CodexThread {
	if r.Codex == nil {
		return nil
	}
	r.Codex.waits.sweep(r.Logf, utc.Now())
	if !r.Codex.On() {
		// Turned off: an empty list ends the sessions announced before.
		r.Codex.open = codexOpen{}
		r.tellCodex(ctx, nil, nil, utc.Now())
		return nil
	}
	r.Codex.resumeAnswers(ctx, r)
	now := utc.Now()
	r.Codex.open.looksAt = r.Hub.Now()
	ts, away := r.Codex.openThreads(ctx, r, now)
	r.Codex.probeStuck(ctx, r, ts, now)
	r.tellCodex(ctx, ts, away, now)
	r.Codex.readToolsAgain(ctx, r, now)
	served := slices.Clone(ts)
	for i := range away {
		served = append(served, away[i].CodexThread)
	}
	r.Codex.usage.follow(ctx, r, served, now)
	return r.Codex.backoff.leasable(ts, now)
}
