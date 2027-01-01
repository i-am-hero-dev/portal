package runnercli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/i-am-hero-dev/agents/providers/claude/runner"
	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runnercli/mocks"
)

// fakeClaudeEnv switches this test binary into a fake `claude`: it prints
// an init event, then answers every stream-json user line on stdin with a
// result event, and exits at EOF, like `claude -p --input-format stream-json`.
const (
	fakeClaudeEnv = "IAMHERO_FAKE_CLAUDE_LOG"
	fakeSession   = "sess-live-1"
)

func init() {
	if logPath := os.Getenv(fakeClaudeEnv); logPath != "" {
		os.Exit(runFakeClaude(logPath))
	}
}

// runFakeClaude records argv and each user line in logPath.
func runFakeClaude(logPath string) int {
	logf, err := os.Create(logPath) //nolint:gosec // test file in a temp dir
	if err != nil {
		return 2
	}
	defer logf.Close() //nolint:errcheck // test helper
	fmt.Fprintf(logf, "ARGS %s\n", strings.Join(os.Args[1:], " "))
	fmt.Printf(`{"type":"system","subtype":"init","session_id":%q}`+"\n", fakeSession)
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m struct {
			Message struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.Message.Content) == 0 {
			continue
		}
		text := m.Message.Content[0].Text
		fmt.Fprintf(logf, "USER %s\n", text)
		time.Sleep(60 * time.Millisecond) // the agent "works" on it
		res, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "session_id": fakeSession, "result": "done: " + text})
		fmt.Println(string(res))
	}
	fmt.Fprintln(logf, "EOF")
	return 0
}

// scriptedMessages is what a source answers from: a queue, and the calls it got.
type scriptedMessages struct {
	mu    sync.Mutex
	queue []string
	calls int
	sids  []string
}

func (s *scriptedMessages) source(t *testing.T) *mocks.MessageSource {
	t.Helper()
	m := mocks.NewMessageSource(t)
	m.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(s.fetch).Maybe()
	return m
}

func (s *scriptedMessages) fetch(_ context.Context, sid string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.sids = append(s.sids, sid)
	if len(s.queue) == 0 {
		return "", nil
	}
	m := s.queue[0]
	s.queue = s.queue[1:]
	return m, nil
}

// runFake runs the fake claude through inputTransport and returns what the
// fake logged and the result events the stream produced.
func runFake(t *testing.T, src messageSource, prompt string) (log string, results []string) {
	t.Helper()
	logPath := t.TempDir() + "/fake.log"
	t.Setenv(fakeClaudeEnv, logPath)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // the fake is this test binary: with -race it exits a second later
	live := newLiveInput(src, 10*time.Millisecond, nil)
	tr := &inputTransport{inner: transport.Local{Binary: os.Args[0]}, live: live}
	rn := runner.New(runner.WithTransport(tr), runner.WithTimeout(20*time.Second), runner.WithModel("haiku"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := rn.RunStream(ctx, runner.Input{Prompt: prompt}, func(ev claudecli.StreamEvent, _ int) {
		live.onEvent(ctx, &ev)
		if ev.IsResult() {
			results = append(results, ev.Result)
		}
	})
	require.NoError(t, err)
	b, err := os.ReadFile(logPath) //nolint:gosec // test file in a temp dir
	require.NoError(t, err)
	return string(b), results
}

func TestLiveInput_FirstPromptThenCloseWhenNothingPending(t *testing.T) {
	src := &scriptedMessages{}
	log, results := runFake(t, src.source(t), "do the task")

	assert.Contains(t, log, "--print", "stream-json input only works with --print")
	assert.Contains(t, log, "--input-format stream-json")
	assert.Contains(t, log, "USER do the task\n", "the prompt is the first user message")
	assert.Equal(t, []string{"done: do the task"}, results)
	assert.True(t, strings.HasSuffix(log, "EOF\n"), "stdin was closed after the result, so the agent exited: %q", log)
	assert.Contains(t, src.sids, fakeSession, "polling uses the session id of the init event")
}

func TestLiveInput_OwnerMessageMidRunReachesAgent(t *testing.T) {
	src := &scriptedMessages{queue: []string{"Messages from iamhero:\n- stop and do X"}}
	log, results := runFake(t, src.source(t), "do the task")

	assert.Contains(t, log, "USER do the task\n")
	assert.Contains(t, log, "USER Messages from iamhero:\n- stop and do X\n", "the owner's text is written as a user message")
	assert.Len(t, results, 2, "the agent answered both")
	assert.True(t, strings.HasSuffix(log, "EOF\n"), "stdin closed once nothing was pending: %q", log)
}

func TestLiveInput_MessageFoundOnFinalDrainKeepsAgentRunning(t *testing.T) {
	// The poller never gets to it: the period is far longer than the run.
	src := &scriptedMessages{queue: []string{"late message"}}
	logPath := t.TempDir() + "/fake.log"
	t.Setenv(fakeClaudeEnv, logPath)
	t.Setenv("GORACE", "atexit_sleep_ms=0") // the fake is this test binary: with -race it exits a second later
	live := newLiveInput(src.source(t), time.Hour, nil)
	tr := &inputTransport{inner: transport.Local{Binary: os.Args[0]}, live: live}
	rn := runner.New(runner.WithTransport(tr), runner.WithTimeout(20*time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var n int
	_, err := rn.RunStream(ctx, runner.Input{Prompt: "first"}, func(ev claudecli.StreamEvent, _ int) {
		live.onEvent(ctx, &ev)
		if ev.IsResult() {
			n++
		}
	})
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the message found when the first result came produced a second turn")
	b, err := os.ReadFile(logPath) //nolint:gosec // test file in a temp dir
	require.NoError(t, err)
	assert.Contains(t, string(b), "USER late message\n")
}

func TestUserMessageLine_Shape(t *testing.T) {
	line, err := userMessageLine("hi \"there\"\nline2")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(string(line), "\n"))
	assert.JSONEq(t, `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hi \"there\"\nline2"}]}}`, string(line))
}

func TestHubMessages_Fetch(t *testing.T) {
	var gotAuth, gotPath, gotSession, gotVia string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		gotSession, gotVia = r.URL.Query().Get("session_id"), r.URL.Query().Get("via")
		_, _ = w.Write([]byte(`{"count":1,"context":"hello"}`))
	}))
	defer srv.Close()
	h := &hubMessages{BaseURL: srv.URL + "/", Token: "run-token", HTTP: srv.Client()}
	text, err := h.Fetch(context.Background(), "sid-9")
	require.NoError(t, err)
	assert.Equal(t, "hello", text)
	assert.Equal(t, "Bearer run-token", gotAuth)
	assert.Equal(t, "/api/v1/agent-messages", gotPath)
	assert.Equal(t, "sid-9", gotSession)
	assert.Equal(t, "channel", gotVia)

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer bad.Close()
	_, err = (&hubMessages{BaseURL: bad.URL, Token: "x", HTTP: bad.Client()}).Fetch(context.Background(), "s")
	require.ErrorContains(t, err, "status 401")
}
