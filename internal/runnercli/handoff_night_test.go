//go:build night

package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The real Claude, against a model that runs in this test: what the owner
// resumes is the conversation the session had.
func TestHandoff_RealClaudeGoesOn(t *testing.T) {
	if os.Getenv("IAMHERO_HANDOFF_CLAUDE") != "1" {
		t.Skip("needs an installed Claude Code")
	}
	var last atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(r.URL.Path, "/messages") || strings.Contains(r.URL.Path, "count") {
			_, _ = w.Write([]byte(`{"input_tokens":1}`))
			return
		}
		last.Store(string(body))
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"fake","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"the answer is HERON"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			var k struct{ Type string }
			_ = json.Unmarshal([]byte(e), &k)
			_, _ = w.Write([]byte("event: " + k.Type + "\ndata: " + e + "\n\n"))
		}
	}))
	defer srv.Close()
	claude := func(dir, config, prompt string, args ...string) string {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "claude", append(args, "--print", "--setting-sources", "user", "--permission-mode", "default")...) //nolint:gosec // fixed arguments of this test
		cmd.Dir, cmd.Stdin = dir, bytes.NewBufferString(prompt)
		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+config, "ANTHROPIC_BASE_URL="+srv.URL, "ANTHROPIC_API_KEY=placeholder")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	ws, _, session, cleaned := endedSession(t, func(work, config, session string) {
		claude(work, config, "which bird is it, QUESTION-ONE", "--session-id", session)
	})
	require.NotEmpty(t, cleaned.Folder)
	login := t.TempDir()
	folder, release, err := ws.openHandoff("0123456789abcdef01234567", session, login)
	require.NoError(t, err)
	defer func() { require.NoError(t, release()) }()
	last.Store("")
	claude(folder, login, "and QUESTION-TWO", "--resume", session)
	for _, want := range []string{"QUESTION-ONE", "the answer is HERON", "QUESTION-TWO"} {
		require.Contains(t, last.Load().(string), want)
	}
}
