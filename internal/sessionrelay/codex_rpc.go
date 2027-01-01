package sessionrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// The Codex app-server daemon (codex 0.178+) listens on a unix socket and
// speaks WebSocket over it; each frame is one JSON-RPC message without the
// "jsonrpc" field. Every Codex TUI on the machine is a client of the same
// daemon, so a second client (us) can start a turn in a thread the person
// has open and the TUI shows it live.

// rpcMsg is one frame: a response (ID set, Method empty), a notification
// (Method set, no ID) or a request from the server (both set).
type rpcMsg struct {
	ID     *int64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

// rpcError is the daemon's refusal of a request. It is a definite answer:
// the request did nothing, so a message can safely go back to the queue.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("codex rpc %d: %s", e.Code, e.Message) }

// codexConn is one connection to the daemon. Responses are matched to
// calls by id; notifications go to the Notes channel. Requests the server
// sends us (approvals) are never answered: the person decides them in the
// TUI, which receives the same request.
type codexConn struct {
	ws    *websocket.Conn
	mu    sync.Mutex
	next  int64
	wait  map[int64]chan rpcMsg
	Notes chan rpcMsg
	done  chan struct{}
	err   error
}

// codexReadLimit bounds one frame: thread metadata can be large, but no call
// may ask for a thread's history, which has no bound (see resumeParams).
const codexReadLimit = 16 << 20

// dialCodex connects to the daemon socket and runs the handshake.
func dialCodex(ctx context.Context, sock string) (*codexConn, error) {
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPClient: hc}) //nolint:bodyclose // closed by the library on upgrade
	if err != nil {
		return nil, fmt.Errorf("codex daemon %s: %w", sock, err)
	}
	ws.SetReadLimit(codexReadLimit)
	c := &codexConn{ws: ws, wait: map[int64]chan rpcMsg{}, Notes: make(chan rpcMsg, 256), done: make(chan struct{})}
	// The reader lives as long as the connection, not the dial's context:
	// Close ends it.
	go c.read() //nolint:gosec // G118: see above
	var init json.RawMessage
	if err := c.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "iamhero-runner", "version": "1"}}, &init); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.notify(ctx, "initialized"); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// read dispatches frames until the connection ends.
func (c *codexConn) read() {
	defer close(c.done)
	for {
		_, b, err := c.ws.Read(context.Background())
		if err != nil {
			c.mu.Lock()
			c.err = err
			c.mu.Unlock()
			return
		}
		var m rpcMsg
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.ID != nil && m.Method == "" {
			c.mu.Lock()
			ch := c.wait[*m.ID]
			delete(c.wait, *m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		c.offer(m)
	}
}

// offer queues a notification for the watcher. Only the two kinds the
// final answer is built from are kept: a turn streams hundreds of deltas
// and tool items, and with them in the buffer the one note that matters
// (item/completed of the answer, turn/completed) could be the one dropped
// on overflow. When even the kept kinds do not fit (nobody is watching, or
// the watcher is far behind), the oldest buffered note makes room, so the
// newest one, the completion, is never the one lost; the reader itself
// never blocks, since responses to calls come through it.
func (c *codexConn) offer(m rpcMsg) {
	if !answerNote(m) {
		return
	}
	for {
		select {
		case c.Notes <- m:
			return
		default:
		}
		select {
		case <-c.Notes:
		default:
		}
	}
}

// answerNote reports whether a notification can end or answer a turn: the
// completed message of the agent (not tools, reasoning or commentary) or the
// end of the turn.
func answerNote(m rpcMsg) bool {
	switch m.Method {
	case "turn/completed":
		return true
	case "item/completed":
		var p struct {
			Item struct {
				Type  string `json:"type"`
				Phase string `json:"phase"`
			} `json:"item"`
		}
		return json.Unmarshal(m.Params, &p) == nil && p.Item.Type == "agentMessage" && (p.Item.Phase == "" || p.Item.Phase == "final_answer")
	}
	return false
}

// callTimeout bounds the wait for one answer; a variable so tests can
// shorten it.
var callTimeout = 20 * time.Second

// errNoAnswer: the request went out but no answer came. The caller cannot
// know whether the daemon acted on it.
var errNoAnswer = errors.New("codex daemon did not answer")

// Call sends a request and decodes the result into out. An *rpcError is a
// refusal; errNoAnswer means the outcome is unknown.
func (c *codexConn) Call(ctx context.Context, method string, params, out any) error {
	c.mu.Lock()
	c.next++
	id := c.next
	ch := make(chan rpcMsg, 1)
	c.wait[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
	}()
	if err := c.write(ctx, map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return fmt.Errorf("send %s: %w", method, err)
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(m.Result, out); err != nil {
			return fmt.Errorf("decode %s: %w", method, err)
		}
		return nil
	case <-c.done:
		// Say why the connection ended (an answer over the read limit ends it
		// too): "did not answer" alone reads as a daemon that is gone.
		c.mu.Lock()
		defer c.mu.Unlock()
		return fmt.Errorf("%s: %w: %w", method, errNoAnswer, c.err)
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, errNoAnswer)
	}
}

func (c *codexConn) notify(ctx context.Context, method string) error {
	return c.write(ctx, map[string]any{"method": method})
}

func (c *codexConn) write(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.ws.Write(ctx, websocket.MessageText, b)
}

// Close ends the connection.
func (c *codexConn) Close() {
	_ = c.ws.Close(websocket.StatusNormalClosure, "") //nolint:errcheck // closing; nothing to do with the error
}

// Done is closed when the connection is gone.
func (c *codexConn) Done() <-chan struct{} { return c.done }
