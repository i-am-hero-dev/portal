package sessionrelay

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"iamhero.dev/pkg/utc"
)

// Codex threads reach the hub only after the person turns the channel on
// for this machine (`iamhero codex on`): it registers every thread open in
// a Codex TUI on the Sessions page, and that should be a choice.

// answerWait bounds how long a delivered message's run (Codex turn, Pi
// run) is watched for its final answer.
const answerWait = 30 * time.Minute

// CodexLink connects the relay to the Codex app-server daemon.
type CodexLink struct {
	// Sock is ~/.codex/app-server-control/app-server-control.sock.
	Sock string
	// Flag is the file whose presence means the channel is on.
	Flag string

	// FoldersFile lists the folders the channel is limited to (see
	// CodexFoldersPath); a thread whose working directory is outside them
	// is neither announced nor written to. Missing or empty: every open
	// thread is served.
	FoldersFile string
	// Cwds, when not empty, replaces the file (tests).
	Cwds []string

	conn    *codexConn
	ann     announcer
	backoff resumeBackoff
	waits   codexWaits  // messages tried and not taken yet
	probing atomic.Bool // a probe round runs (see probeStuck)
	usage   *codexUsage // token usage of the served threads; nil sends none

	open  codexOpen  // the threads not known to be closed
	tools codexTools // the hub build whose tools the threads have
	// Terminals tells how long each Codex terminal of this machine runs; nil
	// asks the system. Replaced in tests.
	Terminals func(ctx context.Context) ([]time.Duration, error)
}

// NewCodexLink uses the standard paths under home.
func NewCodexLink(home string) *CodexLink {
	return &CodexLink{
		Sock: filepath.Join(home, ".codex", "app-server-control", "app-server-control.sock"),
		Flag: CodexFlagPath(home),

		FoldersFile: CodexFoldersPath(home),
		usage:       newCodexUsage(home),
	}
}

// CodexFlagPath is the file `iamhero codex on` creates.
func CodexFlagPath(home string) string {
	return filepath.Join(home, ".config", "iamhero", "codex-channel")
}

// On reports whether the channel is turned on.
func (l *CodexLink) On() bool {
	_, err := os.Stat(l.Flag)
	return err == nil
}

func (l *CodexLink) list(ctx context.Context) (ts []CodexThread, loaded []string, err error) {
	if l.conn != nil {
		select {
		case <-l.conn.Done():
			l.conn = nil
		default:
		}
	}
	if l.conn == nil {
		c, dialErr := dialCodex(ctx, l.Sock)
		if dialErr != nil {
			return nil, nil, dialErr
		}
		l.conn = c
	}
	ts, loaded, err = codexThreads(ctx, l.conn)
	if err != nil {
		l.conn.Close()
		l.conn = nil
		return nil, nil, err
	}
	return ts, loaded, nil
}

// register announces the open threads (see announcer) and ends the sessions
// that are closed.
func (l *CodexLink) register(ctx context.Context, hub *Hub, ts []CodexThread, away []openThread, now time.Time) {
	open := make([]openSession, 0, len(ts)+len(away))
	for i := range ts {
		s := codexSession(&ts[i])
		s.Problem = l.backoff.problem(s.ID)
		open = append(open, s)
	}
	for i := range away {
		if now.Sub(away[i].seenAt) < codexGoneAfter {
			continue
		}
		s := codexSession(&away[i].CodexThread)
		s.Active, s.Problem = false, codexAway
		open = append(open, s)
	}
	l.ann.announce(ctx, hub, open, now)
	sids := l.closed(ctx)
	closedAt := l.open.closedAt(sids)
	if l.open.looksAt.IsZero() { // without a time of this look the hub does not take the proof
		sids = slices.DeleteFunc(sids, func(sid string) bool { _, proved := closedAt[sid]; return proved })
	}
	l.ann.end(ctx, hub, sids, closedAt, l.open.looksAt)
	maps.DeleteFunc(l.open.proved, func(sid string, _ time.Time) bool { _, untold := l.ann.seen[sid]; return !untold })
}

func codexSession(t *CodexThread) openSession {
	return openSession{ID: t.SessionID, Active: t.Active, Cwd: t.Cwd, Remote: t.Remote, Branch: t.Branch, Name: "Codex · " + t.Name}
}

// deliver sends one message into a thread on its own connection, which
// then waits for the turn's final answer and stores it as the reply.
// Only the target thread (named by the session id) is read, never the
// others. A deadline on ctx is the lease's: it bounds the dial, the
// resume and the reads, and is checked again right before the write.
// Outcomes: no daemon, a refusal or any error before the turn/start or
// turn/steer request was written → failed (back to the queue); sent →
// delivered; written without an answer → uncertain.
func (l *CodexLink) deliver(ctx context.Context, r *Relay, m Leased) string {
	threadID := m.SessionID[len(CodexPrefix):]
	if l.backoff.paused(m.SessionID, utc.Now()) {
		l.waits.held(r.Logf, m, utc.Now())
		return Failed // its pause started earlier in this batch
	}
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		l.waits.refused(r.Logf, m, "codex daemon not reachable: "+err.Error(), utc.Now())
		return Failed
	}
	// Rejoining a running thread subscribes this connection to its events;
	// it does not start a second copy of the thread.
	if err = c.Call(ctx, "thread/resume", resumeParams(threadID), nil); err != nil {
		c.Close()
		pause := l.backoff.failed(m.SessionID, utc.Now(), err)
		l.waits.refused(r.Logf, m, "codex thread not open: "+err.Error(), utc.Now())
		r.Logf("session relay: codex thread %s not open, message back to the queue, next try in %s: %v", threadID, pause, err)
		return Failed
	}
	l.backoff.resumed(m.SessionID)
	turn, err := codexSend(ctx, c, threadID, codexBody(m.Text, m.ID), func(t CodexThread) error {
		if gerr := l.mayWrite(ctx, r, t, m); gerr != nil {
			return gerr
		}
		// Before the write: if its confirmation is lost, or this runner stops
		// meanwhile, the answer is still looked for.
		r.awaitAnswer(m, t.TurnID, Uncertain)
		return nil
	})
	if err != nil {
		c.Close()
		var refused *rpcError
		if errors.As(err, &refused) || errors.Is(err, errCodexNotSent) {
			l.waits.refused(r.Logf, m, err.Error(), utc.Now())
			r.endAwait(m.ID)
			return Failed
		}
		r.Logf("session relay: codex send broke off, message marked uncertain: %v", err)
		r.breakAwait(m.ID, err)
		l.waits.ended(r.Logf, m, Uncertain, utc.Now())
		return Uncertain
	}
	r.awaitAnswer(m, turn, Delivered)
	l.waits.ended(r.Logf, m, Delivered, utc.Now())
	// Every message gets its own watch and its own reply, even when two
	// of the same sender went into the same turn: the reply is tied to the
	// message it answers.
	go l.answer(context.WithoutCancel(ctx), r, c, m, threadID, turn)
	return Delivered
}

// codexWriteRoom is how much of the lease must still be left right before
// the write, so the settle after it reaches the hub in time. A variable so
// tests can shorten it.
var codexWriteRoom = 5 * time.Second

// mayWrite is the last check before turn/start or turn/steer, on the
// thread state just read. A refusal means nothing was written.
func (l *CodexLink) mayWrite(ctx context.Context, r *Relay, t CodexThread, m Leased) error {
	sender := senderOf(m)
	// Resume and read can take long; the lease the message came with must
	// not run out before the write, or the hub hands it to someone else.
	if dl, ok := ctx.Deadline(); ok && utc.Now().Add(codexWriteRoom).After(dl) {
		return errors.New("lease too old to write")
	}
	if !l.inFolders(t.Cwd) {
		return fmt.Errorf("thread folder %s is not served", t.Cwd)
	}
	// A running turn is joined only by the sender whose message is in it. A
	// turn whose answer we do not await (we gave up on it,
	// or the person started it in the TUI) has an unknown owner: a
	// session-to-session message would share the final answer with whoever
	// sent into it first, so it is refused (failed → back to the queue,
	// re-delivered after the turn ends). Owner messages (Sessions page,
	// task comment) may still join such a turn: the final answer goes to
	// the owner anyway.
	// Active but no running turn id (thread/turns/list failed or came back
	// empty): we cannot tell whose turn it is, and turn/start would push a
	// second turn into a busy thread. Nothing is written; the message goes
	// back to the queue and is tried again on a fresh read.
	if t.Active && t.TurnID == "" {
		return errors.New("thread is active but its running turn is unknown")
	}
	if t.Active {
		owner, known := r.turnOwner(t.TurnID)
		switch {
		case known && owner != sender:
			return errors.New("running turn belongs to another sender")
		case !known && (sender != "owner" || r.mayBeOthers(m.SessionID, m.ID, sender)):
			return errors.New("running turn has an unknown owner")
		}
	}
	return nil
}

// Reachable reports whether the Codex daemon answers the handshake; for
// `iamhero doctor`.
func (l *CodexLink) Reachable(ctx context.Context) error {
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		return err
	}
	c.Close()
	return nil
}
