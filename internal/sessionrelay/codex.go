package sessionrelay

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

// CodexPrefix marks a Hero session id that stands for a Codex thread:
// "codex-<threadId>". It keeps Codex and Claude ids apart even if they
// ever collide, and the hub's session id rule ([A-Za-z0-9_-]) accepts it.
const CodexPrefix = "codex-"

// CodexThread is one thread open in a Codex TUI (loaded in the daemon).
// Only metadata is read, never the conversation.
type CodexThread struct {
	ID        string
	Cwd       string
	Name      string
	Branch    string
	Remote    string
	Active    bool   // a turn is running
	TurnID    string // the running turn, when Active
	SessionID string // CodexPrefix + ID
}

// threadMeta is the part of thread/read's thread we use.
type threadMeta struct {
	ID     string `json:"id"`
	Cwd    string `json:"cwd"`
	Name   string `json:"name"`
	Status struct {
		Type string `json:"type"`
	} `json:"status"`
	GitInfo *struct {
		Branch    string `json:"branch"`
		OriginURL string `json:"originUrl"`
	} `json:"gitInfo"`
}

// listChunk is the most ids thread/list accepts in includedThreadIds.
const listChunk = 100

// codexThreads lists the threads the daemon has loaded: the ones open in
// a TUI on this machine. The loaded list holds only ids, so the metadata
// (cwd, name, git, status) comes from thread/list restricted to those ids:
// one call per 100 threads, never a thread/read per thread. Discovery
// therefore touches no thread on its own; a thread is read only when a
// message is delivered to it. loaded are the ids the daemon holds, also those
// thread/list left out.
func codexThreads(ctx context.Context, c *codexConn) (ts []CodexThread, loaded []string, err error) {
	var held struct {
		Data []string `json:"data"`
	}
	if err := c.Call(ctx, "thread/loaded/list", map[string]any{}, &held); err != nil {
		return nil, nil, err
	}
	out := make([]CodexThread, 0, len(held.Data))
	for from := 0; from < len(held.Data); from += listChunk {
		ids := held.Data[from:min(from+listChunk, len(held.Data))]
		var page struct {
			Data []threadMeta `json:"data"`
		}
		params := map[string]any{"includedThreadIds": ids, "limit": len(ids)}
		if err := c.Call(ctx, "thread/list", params, &page); err != nil {
			return nil, nil, err
		}
		for _, m := range page.Data {
			out = append(out, threadOf(m))
		}
	}
	return out, held.Data, nil
}

// threadOf turns the daemon's thread metadata into a CodexThread. The
// running turn's id is not known here (see codexThread).
func threadOf(m threadMeta) CodexThread {
	// Only the thread's own name is shown. The preview is the first words
	// of the conversation and may be private, so it is never published;
	// without a name the folder stands in.
	name := m.Name
	if name == "" {
		name = filepath.Base(m.Cwd)
		if name == "." || name == string(filepath.Separator) {
			name = "thread"
		}
	}
	t := CodexThread{ID: m.ID, Cwd: m.Cwd, Name: name, Active: m.Status.Type == "active", SessionID: CodexPrefix + m.ID}
	if m.GitInfo != nil {
		t.Branch, t.Remote = m.GitInfo.Branch, m.GitInfo.OriginURL
	}
	return t
}

// codexThread reads one thread's metadata and, when a turn runs, its id
// (turn/steer must name the running turn). Delivery uses it for the target
// thread only.
func codexThread(ctx context.Context, c *codexConn, id string) (CodexThread, error) {
	var r struct {
		Thread threadMeta `json:"thread"`
	}
	if err := c.Call(ctx, "thread/read", map[string]any{keyThreadID: id}, &r); err != nil {
		return CodexThread{}, err
	}
	r.Thread.ID = id
	t := threadOf(r.Thread)
	if t.Active {
		t.TurnID = lastTurn(ctx, c, id)
	}
	return t, nil
}

// lastTurn returns the newest turn's id if it is still running.
func lastTurn(ctx context.Context, c *codexConn, id string) string {
	var r struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if c.Call(ctx, "thread/turns/list", map[string]any{keyThreadID: id, "limit": 1, "itemsView": "notLoaded"}, &r) != nil || len(r.Data) == 0 {
		return ""
	}
	if r.Data[0].Status != "inProgress" {
		return ""
	}
	return r.Data[0].ID
}

// errCodexNotSent marks a failure before any turn/start or turn/steer request
// was written, so the message certainly did not reach the thread.
var errCodexNotSent = errors.New("codex message not sent")

// codexSend puts text into the thread: a new turn when it is idle, a steer
// into the running turn otherwise. A turn can end between our read and our
// send; the daemon then refuses (wrong or no active turn) and we read the
// state again. It returns the turn the text went into.
//
// gate runs after every thread/read, right before the write, on the state
// just read: it is the last place to refuse (lease about to expire, folder
// not allowed, a turn that belongs to another sender). Its error means
// nothing was written.
func codexSend(ctx context.Context, c *codexConn, threadID, text string, gate func(CodexThread) error) (string, error) {
	input := []map[string]any{{"type": "text", "text": text}}
	var last error
	for range 3 {
		t, err := codexThread(ctx, c, threadID)
		if err != nil {
			// Nothing was written yet: the caller may retry the message.
			return "", fmt.Errorf("%w: %w", errCodexNotSent, err)
		}
		if err = gate(t); err != nil {
			return "", fmt.Errorf("%w: %w", errCodexNotSent, err)
		}
		if t.Active && t.TurnID != "" {
			var r struct {
				TurnID string `json:"turnId"`
			}
			last = c.Call(ctx, "turn/steer", map[string]any{keyThreadID: threadID, "expectedTurnId": t.TurnID, "input": input}, &r)
			if last == nil {
				return r.TurnID, nil
			}
		} else {
			var r struct {
				Turn struct {
					ID string `json:"id"`
				} `json:"turn"`
			}
			last = c.Call(ctx, "turn/start", map[string]any{keyThreadID: threadID, "input": input}, &r)
			if last == nil {
				return r.Turn.ID, nil
			}
		}
		var refused *rpcError
		if !errors.As(last, &refused) {
			return "", last // no answer: unknown outcome, do not try again
		}
	}
	return "", last
}

// codexBody is the text the thread receives. It says where it came from
// and that the final answer of this turn goes back to the owner.
func codexBody(text, id string) string {
	return fmt.Sprintf("Message from iamhero (the owner, via the Sessions page or the dispatcher). Act on it; your final answer in this turn is sent back to the owner.\n\n%s\n\n(%s%s)", text, MarkerPrefix, id)
}
