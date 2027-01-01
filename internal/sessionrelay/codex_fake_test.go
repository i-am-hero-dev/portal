package sessionrelay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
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
	mu       sync.Mutex
	threads  map[string]string        // id → "idle" | "active"
	calls    []string                 // method + key params, in order
	texts    []string                 // input text of start/steer
	refuse   map[string]bool          // methods answered with an error
	hang     map[string]bool          // methods never answered
	lost     bool                     // a start or steer is taken, but its answer does not come back
	cwd      map[string]string        // id → cwd, default "/w/<id>"
	delay    map[string]time.Duration // method → wait before answering
	hold     bool                     // turns do not finish until finish() is called
	subs     map[string][]func(any)   // thread id → connections that resumed it
	started  map[string]string        // thread id → turn started while held, shown as the running one
	history  int                      // size of a thread's history, sent on a resume that does not exclude it
	ended    map[string]string        // thread id → final answer of its held turn, once finished
	onWrite  func()                   // runs when a start or steer arrives, before it is answered
	later    int                      // turns that came after the held one
	conns    []*websocket.Conn
	unlisted bool // thread/list leaves out every thread
	config   *fakeConfig
	noise    int // notifications of no interest sent before each turn's answer
}

func newFakeCodex(t *testing.T, threads map[string]string) (f *fakeCodex, sock string) {
	t.Helper()
	f = &fakeCodex{threads: threads, refuse: map[string]bool{}, hang: map[string]bool{}, cwd: map[string]string{}, delay: map[string]time.Duration{}, subs: map[string][]func(any){}, started: map[string]string{}, ended: map[string]string{}}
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
	f.mu.Lock()
	f.conns = append(f.conns, c)
	f.mu.Unlock()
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
		if _, ok := m.Params["deferImages"]; ok {
			// The real daemon refuses the parameters of its experimental API.
			send(map[string]any{"id": *m.ID, "error": map[string]any{"code": -32600, "message": m.Method + ".deferImages requires experimentalApi capability"}})
			continue
		}
		if refuse || (tid != "" && !known && m.Method != "thread/loaded/list") {
			send(map[string]any{"id": *m.ID, "error": map[string]any{"code": -32600, "message": "thread not found"}})
			continue
		}
		if f.config != nil && strings.HasPrefix(m.Method, "config/") {
			result, refused := f.config.answer(m.Method, m.Params)
			if refused != "" {
				send(map[string]any{"id": *m.ID, "error": map[string]any{"code": -32600, "message": refused}})
				continue
			}
			send(map[string]any{"id": *m.ID, "result": result})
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
				ok = ok && !f.unlisted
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
			var turns []map[string]any
			for i := range f.later {
				turns = append(turns, map[string]any{"id": "turn-later-" + strconv.Itoa(i), "status": "completed"})
			}
			// The summary shows the prompt that started the turn, none that joined it.
			prompt := "typed in the terminal"
			held := map[string]any{"id": "turn-running", "status": "inProgress"}
			if s, ok := f.started[tid]; ok {
				held["id"], prompt = s, f.texts[0]
			}
			held["items"] = []map[string]any{userItem(prompt)}
			if a, ok := f.ended[tid]; ok {
				held["status"] = "completed"
				held["items"] = []map[string]any{userItem(prompt), {"type": "agentMessage", "text": "on it", "phase": "commentary"}, {"type": "agentMessage", "text": a, "phase": "final_answer"}}
			}
			f.mu.Unlock()
			turns = append(turns, held)
			at := 0
			if cur, ok := m.Params["cursor"].(string); ok {
				at, _ = strconv.Atoi(cur)
			}
			limit, _ := m.Params["limit"].(float64)
			end := min(at+int(limit), len(turns))
			res := map[string]any{"data": turns[at:end], "nextCursor": nil}
			if end < len(turns) {
				res["nextCursor"] = strconv.Itoa(end)
			}
			send(map[string]any{"id": *m.ID, "result": res})
		case "thread/items/list":
			f.mu.Lock()
			// The content of a reasoning item is a list of strings.
			items := []map[string]any{{"item": map[string]any{"type": "commandExecution"}}, {"item": map[string]any{"type": "reasoning", "content": []string{"hm"}}}}
			for _, text := range f.texts {
				if m.Params["turnId"] != f.started[tid] {
					break // another turn
				}
				items = append(items, map[string]any{"item": userItem(text)})
			}
			f.mu.Unlock()
			send(map[string]any{"id": *m.ID, "result": map[string]any{"data": items, "nextCursor": nil}})
		case "turn/start", "turn/steer":
			in, _ := m.Params["input"].([]any)
			text := in[0].(map[string]any)["text"].(string)
			f.mu.Lock()
			f.texts = append(f.texts, text)
			onWrite, lost := f.onWrite, f.lost
			f.mu.Unlock()
			if onWrite != nil {
				onWrite()
			}
			turn := "turn-new"
			confirm := send
			if lost {
				confirm = func(any) {}
			}
			if m.Method == "turn/steer" {
				turn = m.Params["expectedTurnId"].(string)
				confirm(map[string]any{"id": *m.ID, "result": map[string]any{"turnId": turn}})
			} else {
				confirm(map[string]any{"id": *m.ID, "result": map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress"}}})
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
			history := strings.Repeat("x", f.history)
			f.mu.Unlock()
			if m.Params["excludeTurns"] == true {
				history = ""
			}
			send(map[string]any{"id": *m.ID, "result": map[string]any{"thread": map[string]any{"id": tid, "turns": history}}})
		default:
			send(map[string]any{"id": *m.ID, "result": map[string]any{}})
		}
	}
}

func userItem(text string) map[string]any {
	return map[string]any{"type": "userMessage", "content": []map[string]any{{"type": "text", "text": text}}}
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
	f.threads[tid], f.ended[tid] = "idle", answer
	subs := append([]func(any){}, f.subs[tid]...)
	f.mu.Unlock()
	for _, send := range subs {
		send(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": tid, "turnId": turn, "item": map[string]any{"type": "agentMessage", "text": answer, "phase": "final_answer"}}})
		send(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": tid, "turn": map[string]any{"id": turn}}})
	}
}

// drop closes every connection, as the end of the runner's process does.
func (f *fakeCodex) drop() {
	f.mu.Lock()
	conns := f.conns
	f.conns = nil
	f.mu.Unlock()
	for _, c := range conns {
		_ = c.CloseNow()
	}
}

func (f *fakeCodex) called(method string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, method+" ") {
			n++
		}
	}
	return n
}
