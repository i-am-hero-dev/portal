package hookcli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	walAppend = `{"type":"assistant","timestamp":"2026-12-19T10:01:00Z","message":{"content":[{"type":"tool_use","name":"mcp__plugin_iamhero_iamhero__wal_append","input":{}}]}}`
	walChat   = `{"type":"assistant","timestamp":"2026-12-19T10:02:00Z","message":{"content":[{"type":"text","text":"should I git push or deploy?"}]}}`
)

type walCall struct {
	path, auth string
	args       map[string]any
}

// walHub answers wal_read with that many entries and records the calls.
func walHub(t *testing.T, status, entries int) (cfg Config, calls *[]walCall) {
	t.Helper()
	calls = &[]walCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		*calls = append(*calls, walCall{r.URL.Path + " " + in.Params.Name, r.Header.Get("Authorization"), in.Params.Arguments})
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"structuredContent": map[string]any{"entries": make([]struct{}, entries)}}})
	}))
	t.Cleanup(srv.Close)
	cfg = testCfg(t, srv.URL)
	setWALMarker(t, cfg.Cwd, "DEMO\n")
	walRepo(t, cfg.Cwd)
	return cfg, calls
}

func setWALMarker(t *testing.T, dir, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".iamhero"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, walMarker), []byte(text), 0o600))
}

func walStop(t *testing.T, extra map[string]any, lines ...string) []byte {
	t.Helper()
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, lines...)
	p := map[string]any{"hook_event_name": "Stop", "session_id": "sess-1", "transcript_path": tr}
	for k, v := range extra {
		p[k] = v
	}
	b, err := json.Marshal(p)
	require.NoError(t, err)
	return b
}

func TestCheckWAL_NoEventPassesWithoutAskingTheHub(t *testing.T) {
	cfg, calls := walHub(t, 200, 0)
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walChat)))
	assert.Empty(t, *calls)
}

func TestCheckWAL_PushWithoutEntryBlocksAndAsksForThisSession(t *testing.T) {
	cfg, calls := walHub(t, 200, 0)
	out := checkWAL(context.Background(), cfg, walStop(t, nil, walPush, walChat))
	require.NotNil(t, out)
	assert.Equal(t, "block", out.Decision)
	assert.Contains(t, out.Reason, `"session_id":"sess-1"`)
	assert.Contains(t, out.Reason, `"project_key":"DEMO"`)
	require.Len(t, *calls, 1)
	c := (*calls)[0]
	assert.Equal(t, "/mcp wal_read", c.path)
	assert.Equal(t, "Bearer tok", c.auth)
	assert.Equal(t, map[string]any{"project_key": "DEMO", "session_id": "sess-1", "since": "2026-12-19T10:00:05Z", "limit": 1.0}, c.args)
}

// The hub decides, not the transcript: an append there may have failed.
func TestCheckWAL_OnlyAnEntryOnTheHubPasses(t *testing.T) {
	cfg, _ := walHub(t, 200, 0)
	assert.NotNil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walPush, walAppend)), "the append failed")

	cfg, calls := walHub(t, 200, 1)
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walPush)))
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walPush, walAppend)))
	assert.Len(t, *calls, 2)
}

func TestCheckWAL_AnOutagePassesWithAWarning(t *testing.T) {
	cfg, _ := walHub(t, 500, 0)
	noToken := cfg
	noToken.Token = ""
	slow := cfg
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server sees the client leave only after the body is read
		<-r.Context().Done()
	}))
	t.Cleanup(hang.Close)
	slow.BaseURL = hang.URL
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		cfg  Config
		want string
	}{
		"error answer": {context.Background(), cfg, "Internal Server Error"},
		"no token":     {context.Background(), noToken, "no token"},
		"no answer":    {short, slow, "in time"},
	} {
		t.Run(name, func(t *testing.T) {
			out := checkWAL(c.ctx, c.cfg, walStop(t, nil, walPush))
			require.NotNil(t, out)
			assert.Empty(t, out.Decision)
			assert.Contains(t, out.SystemMessage, "WAL check skipped")
			assert.Contains(t, out.SystemMessage, c.want)
		})
	}
}

func TestCheckWAL_SilentWhenItIsNotAsked(t *testing.T) {
	cfg, calls := walHub(t, 200, 0)
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, map[string]any{"stop_hook_active": true}, walPush)), "never blocks twice")
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, map[string]any{"hook_event_name": "SubagentStop"}, walPush)))
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, map[string]any{"session_id": "pi-1"}, walPush)))
	cfg.Cwd = t.TempDir()
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walPush)), "a repo without the marker")
	assert.Empty(t, *calls)
}

// The marker belongs to the repo: found from a folder inside it, not from a
// repo nested in it.
func TestCheckWAL_MarkerIsLookedUpInsideTheRepo(t *testing.T) {
	cfg, calls := walHub(t, 200, 1)
	root := cfg.Cwd
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a", "b"), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested", ".git"), 0o750))

	cfg.Cwd = filepath.Join(root, "a", "b")
	checkWAL(context.Background(), cfg, walStop(t, nil, walPush))
	assert.Len(t, *calls, 1)
	cfg.Cwd = filepath.Join(root, "nested")
	assert.Nil(t, checkWAL(context.Background(), cfg, walStop(t, nil, walPush)))
	assert.Len(t, *calls, 1)
}

func TestCheckWAL_ABadMarkerIsSaid(t *testing.T) {
	cfg, calls := walHub(t, 200, 0)
	setWALMarker(t, cfg.Cwd, "not a key\n")
	out := checkWAL(context.Background(), cfg, walStop(t, nil, walPush))
	require.NotNil(t, out)
	assert.Contains(t, out.SystemMessage, "must hold one project key")
	assert.Empty(t, *calls)
}

// Main without a token still says the check was skipped; switched off, it is silent.
func TestMain_NoTokenWarnsAndDisabledIsSilent(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	setWALMarker(t, repo, "DEMO")
	walRepo(t, repo)
	t.Setenv("HOME", home)
	t.Setenv("IAMHERO_HOOK_TOKEN", "")
	t.Setenv("CLAUDE_PROJECT_DIR", repo)
	var out bytes.Buffer
	assert.Zero(t, Main(context.Background(), bytes.NewReader(walStop(t, nil, walPush)), &out))
	var got map[string]string
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	assert.Contains(t, got["systemMessage"], "no token")

	out.Reset()
	t.Setenv("IAMHERO_HOOK_DISABLED", "1")
	assert.Zero(t, Main(context.Background(), bytes.NewReader(walStop(t, nil, walPush)), &out))
	assert.Empty(t, out.String())
}
