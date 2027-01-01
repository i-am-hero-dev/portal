package sessionrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Reasons to stop waiting for an answer for good. Any other error means the
// wait broke and is taken up again.
var (
	errWaitOver  = errors.New("the turn runs longer than the relay waits")
	errTurnGone  = errors.New("the thread no longer has the turn")
	errNotServed = errors.New("the thread's folder is no longer served")
)

// answer marks the message read (the turn took it in), waits for the
// final answer and stores it.
func (l *CodexLink) answer(ctx context.Context, r *Relay, c *codexConn, m Leased, threadID, turn string) {
	defer c.Close()
	if err := r.Hub.Seen(ctx, m.SessionID, []string{m.ID}); err != nil {
		r.Logf("session relay: codex read mark: %v", err)
	}
	text, err := finalAnswer(ctx, c, turn, answerWait)
	l.unsubscribe(ctx, r, c, threadID)
	l.answered(ctx, r, awaitedMsg{id: m.ID, SessionID: m.SessionID, Turn: turn}, text, err)
}

// answered ends a wait: it stores the answer, gives up, or leaves the message
// for the next poll.
func (l *CodexLink) answered(ctx context.Context, r *Relay, a awaitedMsg, text string, err error) {
	switch {
	case errors.Is(err, errWaitOver), errors.Is(err, errTurnGone), errors.Is(err, errNotServed):
		r.Logf("session relay: no answer to %s: %v", a.id, err)
	case err != nil:
		r.breakAwait(a.id, err)
		return
	case text != "":
		if err := r.sendReply(ctx, a.SessionID, text, a.id); err != nil {
			r.Logf("session relay: codex reply not stored: %v", err)
		}
	}
	r.endAwait(a.id)
}

func (l *CodexLink) unsubscribe(ctx context.Context, r *Relay, c *codexConn, threadID string) {
	if err := c.Call(ctx, "thread/unsubscribe", map[string]any{keyThreadID: threadID}, nil); err != nil {
		r.Logf("session relay: codex unsubscribe: %v", err)
	}
}

// resumeAnswers waits again for the answers whose wait broke.
func (l *CodexLink) resumeAnswers(ctx context.Context, r *Relay) {
	for _, a := range r.takeBroken(CodexPrefix, func(string) bool { return true }) {
		go func() {
			text, err := l.rejoin(ctx, r, a)
			l.answered(ctx, r, a, text, err)
		}()
	}
}

// rejoin gets the answer of a turn that an earlier connection waited for. A
// turn that is over is only read: resuming its thread could open one whose
// terminal is closed.
func (l *CodexLink) rejoin(ctx context.Context, r *Relay, a awaitedMsg) (string, error) {
	threadID := a.SessionID[len(CodexPrefix):]
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		return "", err
	}
	defer c.Close()
	t, err := codexThread(ctx, c, threadID)
	if err != nil {
		return "", err
	}
	if !l.inFolders(t.Cwd) {
		return "", errNotServed
	}
	if a.Unsure {
		if a.Turn, err = turnOfMessage(ctx, c, t, a); err != nil {
			return "", err
		}
		r.foundTurn(a.id, a.Turn)
		if err = r.Hub.Seen(ctx, a.SessionID, []string{a.id}); err != nil {
			r.Logf("session relay: codex read mark: %v", err)
		}
	}
	text, over, err := storedAnswer(ctx, c, threadID, a.Turn)
	if err != nil || over {
		return text, err
	}
	if err = c.Call(ctx, "thread/resume", resumeParams(threadID), nil); err != nil {
		return "", err
	}
	defer l.unsubscribe(ctx, r, c, threadID)
	// It may have ended just before we joined.
	if text, over, err = storedAnswer(ctx, c, threadID, a.Turn); err != nil || over {
		return text, err
	}
	if text, err = finalAnswer(ctx, c, a.Turn, answerWait); err != nil || text != "" {
		return text, err
	}
	// The answer can be older than our joining, only the turn's end newer.
	text, _, err = storedAnswer(ctx, c, threadID, a.Turn)
	return text, err
}

// finalAnswer waits for the turn to end and returns the agent's final
// answer in it; "" when the turn ended without one.
// Only this one text goes back to the owner, never tool output or the
// rest of the conversation.
func finalAnswer(ctx context.Context, c *codexConn, turnID string, limit time.Duration) (string, error) {
	over := time.NewTimer(limit)
	defer over.Stop()
	answer := ""
	for {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("wait for the turn: %w", ctx.Err())
		case <-over.C:
			return "", errWaitOver
		case <-c.Done():
			return "", errNoAnswer
		case m := <-c.Notes:
			switch m.Method {
			case "item/completed":
				if a, ok := agentAnswer(m.Params, turnID); ok {
					answer = a
				}
			case "turn/completed":
				if turnOf(m.Params) == turnID {
					return answer, nil
				}
			}
		}
	}
}

// agentItem is the part of a thread item that can be an answer or a prompt.
type agentItem struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Phase string `json:"phase"`
	// Content is the text of a prompt (type userMessage). Other types have
	// another shape here, so it is decoded only for a prompt (see asks).
	Content json.RawMessage `json:"content"`
}

// final: the agent's answer, not a tool call and not commentary.
func (it agentItem) final() bool {
	return it.Type == "agentMessage" && it.Text != "" && (it.Phase == "" || it.Phase == "final_answer")
}

// agentAnswer reads a completed final-answer message of the given turn.
func agentAnswer(params json.RawMessage, turnID string) (string, bool) {
	var p struct {
		TurnID string    `json:"turnId"`
		Item   agentItem `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil || p.TurnID != turnID || !p.Item.final() {
		return "", false
	}
	return strings.TrimSpace(p.Item.Text), true
}

func turnOf(params json.RawMessage) string {
	var p struct {
		TurnID string `json:"turnId"`
		Turn   struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	if p.Turn.ID != "" {
		return p.Turn.ID
	}
	return p.TurnID
}
