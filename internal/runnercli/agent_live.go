package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/i-am-hero-dev/agents/transport"
)

// This file lets the owner talk to an auto run's agent while it works.
// `claude -p` normally reads its whole prompt from stdin and sees EOF, so
// nothing can be added later. With `--input-format stream-json` stdin stays
// open and every line is one user message; claude answers each in the same
// session and exits only when stdin closes. So the runner keeps stdin open,
// polls the hub for messages addressed to the run's session (the same queue
// the interactive channel plugin reads) and writes each as a user message.

// messageSource hands over the owner's pending messages for one session.
// The hub acks what it returns, so a text taken from it must be written.
type messageSource interface {
	// Fetch returns the pending messages as one text, "" when there are none.
	Fetch(ctx context.Context, sessionID string) (string, error)
}

// liveInput owns the open stdin of one agent and the polling that feeds it.
type liveInput struct {
	src   messageSource
	every time.Duration
	log   *zap.Logger

	// mu guards w and closed, and is held across a fetch together with the
	// write that follows it: a message the hub already acked is never dropped
	// because stdin was closed between the two.
	mu     sync.Mutex
	w      io.WriteCloser
	closed bool
	// pollWarned: the first failed poll was logged as a warning.
	pollWarned bool

	sid       string // session of the init event, set under mu
	startOnce sync.Once
}

// newLiveInput builds the feed; every is the poll period.
func newLiveInput(src messageSource, every time.Duration, log *zap.Logger) *liveInput {
	if log == nil {
		log = zap.NewNop()
	}
	return &liveInput{src: src, every: every, log: log}
}

// userMessageLine is one stream-json user message, newline included.
func userMessageLine(text string) ([]byte, error) {
	type block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type message struct {
		Role    string  `json:"role"`
		Content []block `json:"content"`
	}
	line, err := json.Marshal(struct {
		Type    string  `json:"type"`
		Message message `json:"message"`
	}{Type: "user", Message: message{Role: "user", Content: []block{{Type: "text", Text: text}}}})
	if err != nil {
		return nil, fmt.Errorf("encode user message: %w", err)
	}
	return append(line, '\n'), nil
}

// attach gives the feed the agent's stdin (after the first prompt is in).
func (l *liveInput) attach(w io.WriteCloser) {
	l.mu.Lock()
	l.w = w
	l.mu.Unlock()
}

// writeLocked writes one user message; the caller holds mu.
func (l *liveInput) writeLocked(text string) error {
	if l.w == nil {
		return fmt.Errorf("agent stdin is not attached")
	}
	line, err := userMessageLine(text)
	if err != nil {
		return err
	}
	if _, err := l.w.Write(line); err != nil {
		return fmt.Errorf("write to agent stdin: %w", err)
	}
	return nil
}

// closeLocked ends stdin so the agent exits after what it has; mu is held.
func (l *liveInput) closeLocked() {
	if l.closed || l.w == nil {
		return
	}
	l.closed = true
	if err := l.w.Close(); err != nil {
		l.log.Debug("close agent stdin", zap.Error(err))
	}
}

// pull moves what the hub holds for the session into the agent. Under mu so
// a pull and the final drain never interleave.
func (l *liveInput) pull(ctx context.Context, sessionID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	text, err := l.src.Fetch(ctx, sessionID)
	if err != nil {
		// A failed poll is retried on the next tick; the run goes on. The
		// first failure is a warning, so a hub that refuses every poll
		// shows in the runner log; the repeats stay at debug.
		if !l.pollWarned {
			l.pollWarned = true
			l.log.Warn("poll owner messages failed (retrying)", zap.Error(err))
		} else {
			l.log.Debug("poll owner messages", zap.Error(err))
		}
		return
	}
	if text == "" {
		return
	}
	if err := l.writeLocked(text); err != nil {
		l.log.Warn("owner message not delivered to the agent", zap.Error(err))
	}
}

// poll fetches every `every` until ctx ends or stdin is closed.
func (l *liveInput) poll(ctx context.Context, sessionID string) {
	t := time.NewTicker(l.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.pull(ctx, sessionID)
		}
	}
}

// finish runs when the agent's result arrives: one last fetch; a message
// found keeps the agent going (its next result comes back here), none closes
// stdin so the process exits as it did before stdin stayed open.
func (l *liveInput) finish(ctx context.Context, sessionID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	text, err := l.src.Fetch(ctx, sessionID)
	if err != nil {
		l.log.Debug("final poll of owner messages", zap.Error(err))
	}
	if text != "" {
		werr := l.writeLocked(text)
		if werr == nil {
			return
		}
		l.log.Warn("owner message not delivered to the agent", zap.Error(werr))
	}
	l.closeLocked()
}

// onEvent is the stream callback: the init event names the session and
// starts the polling, a result event hands over to finish. ctx bounds the
// polling to the run.
func (l *liveInput) onEvent(ctx context.Context, ev *claudecli.StreamEvent) {
	switch {
	case ev.Type == "system" && ev.Subtype == "init" && ev.SessionID != "":
		l.startOnce.Do(func() { go l.poll(ctx, ev.SessionID) })
		l.sessionID(ev.SessionID)
	case ev.IsResult():
		l.finish(ctx, l.sessionID(""))
	}
}

// sessionID remembers the session of the init event and returns it.
func (l *liveInput) sessionID(set string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if set != "" {
		l.sid = set
	}
	return l.sid
}

// liveInputPoll is how often the hub is asked for the owner's messages.
const liveInputPoll = 3 * time.Second

// liveInput is the stdin feed of this run, nil when the run takes no
// messages: a review session stays independent of the owner's chat, and
// without a hub address or run token there is nobody to ask.
func (a *AgentRun) liveInput() *liveInput {
	if a.Review != "" || a.HubURL == "" || a.Run.MCPToken == "" {
		return nil
	}
	src := &hubMessages{BaseURL: a.HubURL, Token: a.Run.MCPToken, HTTP: &http.Client{Timeout: fetchLimit}}
	return newLiveInput(src, liveInputPoll, a.Log)
}

// withLiveInput wraps the sandbox so the agent's stdin stays open for owner
// messages; without a feed it returns the sandbox itself and a nil liveInput.
func (a *AgentRun) withLiveInput(box transport.Transport) (transport.Transport, *liveInput) {
	live := a.liveInput()
	if live == nil {
		return box, nil
	}
	return &inputTransport{inner: box, live: live}, live
}
