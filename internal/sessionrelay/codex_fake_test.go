package sessionrelay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// fakeCodex is a stand-in for the Codex app-server daemon: WebSocket over
// a unix socket, threads with a status, and turns that finish with a final
// answer right away.
type fakeCodex struct {
	mu      sync.Mutex
	threads map[string]string        // id → "idle" | "active"
	calls   []string                 // method + key params, in order
	texts   []string                 // input text of start/steer
	refuse  map[string]bool          // methods answered with an error
	hang    map[string]bool          // methods never answered
	cwd     map[string]string        // id → cwd, default "/w/<id>"
	delay   map[string]time.Duration // method → wait before answering
	hold    bool                     // turns do not finish until finish() is called
	subs    map[string][]func(any)   // thread id → connections that resumed it
	started map[string]string        // thread id → turn started while held, shown as the running one
	noise   int                      // notifications of no interest sent before each turn's answer
}

func newFakeCodex(t *testing.T, threads map[string]string) (f *fakeCodex, sock string) {
	t.Helper()
	f = &fakeCodex{threads: threads, refuse: map[string]bool{}, hang: map[string]bool{}, cwd: map[string]string{}, delay: map[string]time.Duration{}, subs: map[string][]func(any){}, started: map[string]string{}}
	sock = filepath.Join(shortDir(t), "cx.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		f.serve(r.Context(), c)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f, sock
}

func (f *fakeCodex) serve(ctx context.Context, c *websocket.Conn) {
	send := func(v any) {
		b, _ := json.Marshal(v)
		_ = c.Write(ctx, websocket.MessageText, b)
	}
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		var m struct {
			ID     *int64         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(b, &m) != nil || m.ID == nil {
			continue
		}
		tid, _ := m.Params["threadId"].(string)
		f.mu.Lock()
		f.calls = append(f.calls, m.Method+" "+tid)
		refuse := f.refuse[m.Method]
		hang := f.hang[m.Method]
		wait := f.delay[m.Method]
		state, known := f.threads[tid]
		f.mu.Unlock()
		if hang {
			continue
		}
		time.Sleep(wait)
		if refuse || (tid != "" && !known && m.Method != "thread/loaded/list") {
			send(map[string]any{"id": *m.ID, "error": map[string]any{"code": -32600, "message": "thread not found"}})
			continue
		}
		switch m.Method {
		case "thread/loaded/list":
			f.mu.Lock()
			ids := make([]string, 0, len(f.threads))
			for id := range f.threads {
				ids = append(ids, id)
			}
			f.mu.Unlock()
			send(map[string]any{"id": *m.ID, "result": map[string]any{"data": ids}})
		case "thread/list":
			// Metadata of the asked ids, as the real daemon's thread/list does.
			var out []map[string]any
			ids, _ := m.Params["includedThreadIds"].([]any)
			for _, v := range ids {
				id, _ := v.(string)
				f.mu.Lock()
				st, ok := f.threads[id]
				f.mu.Unlock()
				if ok {
					out = append(out, map[string]any{
						"id": id, "cwd": f.cwdOf(id), "preview": "secret preview", "status": map[string]string{"type": st},
						"gitInfo": map[string]string{"branch": "main", "originUrl": "git@example.com:acme/x.git"},
					})
				}
			}
			send(map[string]any{"id": *m.ID, "result": map[string]any{"data": out}})
		case "thread/read":
			send(map[string]any{"id": *m.ID, "result": map[string]any{"thread": map[string]any{
				"id": tid, "cwd": f.cwdOf(tid), "preview": "secret preview", "status": map[string]string{"type": state},
				"gitInfo": map[string]string{"branch": "main", "originUrl": "git@example.com:acme/x.git"},
			}}})
		case "thread/turns/list":
			f.mu.Lock()
			running := "turn-running"
			if s, ok := f.started[tid]; ok {
				running = s
			}
			f.mu.Unlock()
			send(map[string]any{"id": *m.ID, "result": map[string]any{"data": []map[string]string{{"id": running, "status": "inProgress"}}}})
		case "turn/start", "turn/steer":
			in, _ := m.Params["input"].([]any)
			text := in[0].(map[string]any)["text"].(string)
			f.mu.Lock()
			f.texts = append(f.texts, text)
			f.mu.Unlock()
			turn := "turn-new"
			if m.Method == "turn/steer" {
				turn = m.Params["expectedTurnId"].(string)
				send(map[string]any{"id": *m.ID, "result": map[string]any{"turnId": turn}})
			} else {
				send(map[string]any{"id": *m.ID, "result": map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress"}}})
			}
			f.mu.Lock()
			hold := f.hold
			f.mu.Unlock()
			if hold {
				if m.Method == "turn/start" {
					// A held turn keeps the thread busy until finish().
					f.mu.Lock()
					f.threads[tid], f.started[tid] = "active", turn
					f.mu.Unlock()
				}
				continue
			}
			f.mu.Lock()
			noise := f.noise
			f.mu.Unlock()
			for i := 0; i < noise; i++ {
				send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": tid, "turnId": turn, "delta": "x"}})
				send(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": tid, "turnId": turn, "item": map[string]any{"type": "commandExecution"}}})
			}
			send(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": tid, "turnId": turn, "item": map[string]any{"type": "agentMessage", "text": "working on it", "phase": "commentary"}}})
			send(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": tid, "turnId": turn, "item": map[string]any{"type": "agentMessage", "text": "done: " + tid, "phase": "final_answer"}}})
			send(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": tid, "turn": map[string]any{"id": turn}}})
		case "thread/resume":
			f.mu.Lock()
			f.subs[tid] = append(f.subs[tid], send)
			f.mu.Unlock()
			send(map[string]any{"id": *m.ID, "result": map[string]any{}})
		default:
			send(map[string]any{"id": *m.ID, "result": map[string]any{}})
		}
	}
}

func (f *fakeCodex) cwdOf(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.cwd[id]; ok {
		return c
	}
	return "/w/" + id
}

// finish ends a held turn: the thread goes idle and every connection that
// resumed it gets the final answer and the completion.
func (f *fakeCodex) finish(tid, answer string) { //nolint:unparam // tid names the thread; today every test finishes the same one
	const turn = "turn-new" // every turn the fake starts has this id
	f.mu.Lock()
	f.threads[tid] = "idle"
	subs := append([]func(any){}, f.subs[tid]...)
	f.mu.Unlock()
	for _, send := range subs {
		send(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": tid, "turnId": turn, "item": map[string]any{"type": "agentMessage", "text": answer, "phase": "final_answer"}}})
		send(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": tid, "turn": map[string]any{"id": turn}}})
	}
}
