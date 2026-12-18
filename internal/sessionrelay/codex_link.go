package sessionrelay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	watches codexWatches
}

// NewCodexLink uses the standard paths under home.
func NewCodexLink(home string) *CodexLink {
	return &CodexLink{
		Sock: filepath.Join(home, ".codex", "app-server-control", "app-server-control.sock"),
		Flag: CodexFlagPath(home),

		FoldersFile: CodexFoldersPath(home),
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

// threads lists the open threads, reconnecting when the daemon restarted.
// No daemon (Codex not running) is not an error: there is nothing to serve.
func (l *CodexLink) threads(ctx context.Context) []CodexThread {
	if l.conn != nil {
		select {
		case <-l.conn.Done():
			l.conn = nil
		default:
		}
	}
	if l.conn == nil {
		c, err := dialCodex(ctx, l.Sock)
		if err != nil {
			return nil
		}
		l.conn = c
	}
	ts, err := codexThreads(ctx, l.conn)
	if err != nil {
		l.conn.Close()
		l.conn = nil
		return nil
	}
	return l.limit(ts)
}

// register announces the open threads (see announcer).
func (l *CodexLink) register(ctx context.Context, hub *Hub, ts []CodexThread, now time.Time) {
	open := make([]openSession, 0, len(ts))
	for _, t := range ts {
		open = append(open, openSession{
			ID: t.SessionID, Active: t.Active, Cwd: t.Cwd,
			Remote: t.Remote, Branch: t.Branch, Name: "Codex · " + t.Name,
		})
	}
	l.ann.announce(ctx, hub, open, now)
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
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		r.Logf("session relay: codex daemon not reachable, message back to the queue: %v", err)
		return Failed
	}
	// Rejoining a running thread subscribes this connection to its events;
	// it does not start a second copy of the thread.
	if err = c.Call(ctx, "thread/resume", map[string]any{"threadId": threadID}, nil); err != nil {
		c.Close()
		r.Logf("session relay: codex thread %s not open, message back to the queue: %v", threadID, err)
		return Failed
	}
	sender := senderOf(m)
	turn, err := codexSend(ctx, c, threadID, codexBody(m.Text, m.ID), func(t CodexThread) error { return l.mayWrite(ctx, t, sender) })
	if err != nil {
		c.Close()
		var refused *rpcError
		if errors.As(err, &refused) || errors.Is(err, errCodexNotSent) {
			r.Logf("session relay: codex did not take the message, back to the queue: %v", err)
			return Failed
		}
		r.Logf("session relay: codex send broke off, message marked uncertain: %v", err)
		return Uncertain
	}
	l.watches.add(turn, sender)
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
func (l *CodexLink) mayWrite(ctx context.Context, t CodexThread, sender string) error {
	// Resume and read can take long; the lease the message came with must
	// not run out before the write, or the hub hands it to someone else.
	if dl, ok := ctx.Deadline(); ok && utc.Now().Add(codexWriteRoom).After(dl) {
		return errors.New("lease too old to write")
	}
	if !l.inFolders(t.Cwd) {
		return fmt.Errorf("thread folder %s is not served", t.Cwd)
	}
	// A running turn is joined only by the sender that owns its watch. A
	// turn with no watch of ours (the runner restarted, the watch ended,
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
		owner, known := l.watches.ownerOf(t.TurnID)
		switch {
		case known && owner != sender:
			return errors.New("running turn belongs to another sender")
		case !known && sender != "owner":
			return errors.New("running turn has an unknown owner")
		}
	}
	return nil
}

// answer marks the message read (the turn took it in), waits for the
// final answer and stores it.
func (l *CodexLink) answer(ctx context.Context, r *Relay, c *codexConn, m Leased, threadID, turn string) {
	defer c.Close()
	defer l.watches.drop(turn)
	if err := r.Hub.Seen(ctx, m.SessionID, []string{m.ID}); err != nil {
		r.Logf("session relay: codex read mark: %v", err)
	}
	text := finalAnswer(ctx, c, turn, answerWait)
	if err := c.Call(ctx, "thread/unsubscribe", map[string]any{"threadId": threadID}, nil); err != nil {
		r.Logf("session relay: codex unsubscribe: %v", err)
	}
	if text == "" {
		return
	}
	if err := r.sendReply(ctx, m.SessionID, text, m.ID); err != nil {
		r.Logf("session relay: codex reply not stored: %v", err)
	}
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
