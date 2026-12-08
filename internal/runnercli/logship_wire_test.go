package runnercli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tggo/claude-agent-go/claudecli"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestFormatEvent(t *testing.T) {
	parse := func(raw string) *claudecli.StreamEvent {
		ev := claudecli.ParseStreamLine([]byte(raw))
		require.NotNil(t, ev)
		return ev
	}
	require.Equal(t, "I will read the file.\n▸ Read {\"file_path\":\"/a/b.go\"}\n", formatEvent(parse(
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"I will read the file."},{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/a/b.go"}}]}}`)))
	require.Equal(t, "  ◂ package a …\n", formatEvent(parse(
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"package a\nfunc x() {}"}]}}`)))
	require.Equal(t, "  ◂ error: no such file\n", formatEvent(parse(
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":[{"type":"text","text":"no such file"}]}]}}`)))
	require.Equal(t, "✓ finished: all done\n", formatEvent(parse(`{"type":"result","subtype":"success","result":"all done"}`)))
	require.Equal(t, "✗ finished with an error: boom\n", formatEvent(parse(`{"type":"result","is_error":true,"result":"boom"}`)))
	require.Empty(t, formatEvent(parse(`{"type":"system","subtype":"init","session_id":"s"}`)))
	require.Empty(t, formatEvent(parse(`{"type":"user","message":{"role":"user","content":"a plain prompt"}}`)))
	require.Equal(t, "  sub says hi\n", formatEvent(parse(`{"type":"assistant","parent_tool_use_id":"t9","message":{"content":[{"type":"text","text":"sub says hi"}]}}`)))

	long := strings.Repeat("x", 3000)
	got := formatEvent(parse(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}`))
	require.Less(t, len(got), 1600, "a long answer is clipped")
	require.Contains(t, formatEvent(parse(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"a && b <c>"}}]}}`)), `a && b <c>`, "no HTML escaping, so values mask as written")
}

func TestCleanScreen(t *testing.T) {
	in := "dev@Mac /Volumes/Work                                                    [21:31:28]\r\n> $ ls\x1b[32m ok\x1b[0m\n\n\n\n\nnext   \n"
	require.Equal(t, "dev@Mac /Volumes/Work  [21:31:28]\n> $ ls ok\n\nnext", cleanScreen(in))
}

func TestClient_SendLog(t *testing.T) {
	var gotPath, gotQuery, gotAuth, gotType, gotBody string
	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotAuth, gotType = r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "ihrn_tok")
	require.NoError(t, c.SendLog(context.Background(), runA, "hello\n", false))
	require.Equal(t, "/api/runner/v1/runs/"+runA+"/log", gotPath)
	require.Empty(t, gotQuery)
	require.Equal(t, "Bearer ihrn_tok", gotAuth)
	require.Contains(t, gotType, "text/plain")
	require.Equal(t, "hello\n", gotBody)
	require.NoError(t, c.SendLog(context.Background(), runA, "s", true))
	require.Equal(t, "replace=1", gotQuery)

	status = http.StatusNotFound
	require.ErrorIs(t, c.SendLog(context.Background(), runA, "x", false), ErrRunGone)
	status = http.StatusTooManyRequests
	var he *HubError
	require.ErrorAs(t, c.SendLog(context.Background(), runA, "x", false), &he)
	require.Equal(t, http.StatusTooManyRequests, he.Status)
}

// logHub is an autoHub that also takes log output.
type logHub struct {
	autoHub
	sender fakeSender
}

func (h *logHub) SendLog(ctx context.Context, runID, text string, replace bool) error {
	return h.sender.SendLog(ctx, runID, text, replace)
}

func TestAuto_AgentOutputReachesTheHubMaskedBeforeExited(t *testing.T) {
	const token = "ihr_abcdefghijklmnopqrstuvwx" // the run's MCP token
	hub := &logHub{autoHub: autoHub{run: &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, MCPToken: token, EndpointBase: "https://c.example", EndpointKey: "ck-endpoint-key-1"}}}
	l := newLoop(t, hub)
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		require.NotNil(t, a.Out, "an auto run streams its events")
		a.Out("agent: calling with " + token + " and key ck-endpoint-key-1\n")
		a.Out("last words, no newline")
		done := make(chan error, 1)
		done <- nil
		return done, func() {}, nil
	}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	got := hub.sender.all()
	require.Equal(t, "agent: calling with *** and key ***\nlast words, no newline", got)
	require.NotContains(t, got, token)
}

// readHerdr is fakeHerdr that also answers `hc read` with a screen.
type readHerdr struct{ fakeHerdr }

func (f *readHerdr) run(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == "hc" && args[1] == "read" {
		f.mu.Lock()
		f.calls = append(f.calls, strings.Join(args, " "))
		f.mu.Unlock()
		return []byte(`{"complete":true,"text":"> $ claude\nworking with token ghp_abcdefghijklmnopqrstuvwxyz0123   \n"}`), nil
	}
	return f.fakeHerdr.run(ctx, args...)
}

func TestHandsOn_TerminalScreenGoesToTheLogShipper(t *testing.T) {
	fh := &readHerdr{}
	f := &fakeSender{}
	ship := newShipper(f)
	h := &HandsOn{Herdr: &Herdr{Run: fh.run}, Run: &proto.Run{TaskKey: "HERO-9"}, Folder: "/x", Poll: time.Millisecond, Ship: ship}
	done, _, err := h.Start(context.Background())
	require.NoError(t, err)
	<-done
	require.Contains(t, fh.joined(), "hc read t7 --json --lines 150")
	ship.flush(context.Background(), false)
	require.Len(t, f.posts, 1, "the same screen is sent once")
	require.Equal(t, posted{"> $ claude\nworking with token ***", true}, f.posts[0], "a snapshot replaces, masked and without padding")
}
