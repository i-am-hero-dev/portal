package hookcli

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func testCfg(t *testing.T, url string) Config {
	t.Helper()
	return Config{Token: "tok", BaseURL: url, Machine: "m1", StateDir: t.TempDir(), Cwd: t.TempDir(), User: "alice", HTTP: &http.Client{}}
}

func TestRedact(t *testing.T) {
	secrets := []string{
		"token=abc123def", "password: hunter2", "sk-" + strings.Repeat("a", 20), "ghp_" + strings.Repeat("b", 25),
		"ihr_" + strings.Repeat("c", 20), "ihrn_" + strings.Repeat("c", 20), "ihrr_" + strings.Repeat("d", 20),
		"ihk_" + strings.Repeat("e", 20), "ihv_" + strings.Repeat("f", 20), "AKIA" + strings.Repeat("D", 16),
		"xoxb-1234567890-abc", "sk-ant-api03-" + strings.Repeat("A", 24), "ghs_" + strings.Repeat("g", 25),
		"-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----",
		"Authorization: Bearer abcdef123456", "curl -H 'Bearer abcdef123456'",
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4",
	}
	for _, s := range secrets {
		t.Run(s[:8], func(t *testing.T) {
			out := Redact("before " + s + " after")
			assert.Contains(t, out, "[REDACTED]")
			assert.True(t, strings.HasPrefix(out, "before "))
			for _, leak := range []string{"MIIE", "abcdef123456", "SflKxwRJSMeKKF2QT4", "hunter2", "AAAAAAAAAAAAAAAA"} {
				assert.NotContains(t, out, leak)
			}
		})
	}
	t.Run("url credentials keep the host", func(t *testing.T) {
		out := Redact("https://bob:hunter22pw@github.com/a/b.git")
		assert.Equal(t, "https://[REDACTED]@github.com/a/b.git", out)
	})
	t.Run("plain text untouched", func(t *testing.T) {
		assert.Equal(t, "go test ./... && echo ok", Redact("go test ./... && echo ok"))
	})
}

func TestCleanValue_KeysAndCaps(t *testing.T) {
	got := cleanValue(map[string]any{
		"api_key": "plain", "n": json.Number("5"), "nested": map[string]any{"Password": "pw"},
		"long": strings.Repeat("я", 30),
	}, "", 10).(map[string]any)
	assert.Equal(t, "[REDACTED]", got["api_key"])
	assert.Equal(t, map[string]any{"Password": "[REDACTED]"}, got["nested"])
	assert.Equal(t, json.Number("5"), got["n"])
	assert.Equal(t, strings.Repeat("я", 10)+"…[truncated]", got["long"])
}

func TestBuildEventBody_Throttle(t *testing.T) {
	ctx := context.Background()
	cfg := testCfg(t, "")
	post := func(tool string) []byte {
		return []byte(`{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"` + tool + `"}`)
	}
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("Bash")), "first event goes")
	assert.Nil(t, BuildEventBody(ctx, cfg, post("Bash")), "second within 30 s is throttled")
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("mcp__iamhero__claim_task")), "claim bypasses")
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("mcp__iamhero__release_task")), "release bypasses")
	assert.NotNil(t, BuildEventBody(ctx, cfg, []byte(`{"session_id":"s1","hook_event_name":"UserPromptSubmit"}`)), "other events are never throttled")
	state := filepath.Join(cfg.StateDir, "iamhero-hook-s1.ts")
	old := utc.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(state, old, old))
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("Bash")), "after the window it goes again")
}

func TestBuildEventBody_BadInput(t *testing.T) {
	cfg := testCfg(t, "")
	for _, p := range []string{``, `not json`, `[1]`, `{}`, `{"session_id":""}`} {
		assert.Nil(t, BuildEventBody(context.Background(), cfg, []byte(p)), p)
	}
}

func TestBuildEventBody_RedactsAndAddsContext(t *testing.T) {
	cfg := testCfg(t, "")
	t.Setenv("CLAUDE_PLUGIN_ROOT", "/p/iamhero/0.1.0-1c5372a")
	body := BuildEventBody(context.Background(), cfg, []byte(`{"session_id":"s2","hook_event_name":"Stop","prompt":"use token=abc123 <b>","n":1.5}`))
	require.NotNil(t, body)
	var got map[string]any
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "use [REDACTED] <b>", got["prompt"])
	assert.Contains(t, string(body), "<b>", "no HTML escaping")
	assert.Equal(t, 1.5, got["n"])
	assert.Equal(t, "alice", got["_iamhero"].(map[string]any)["os_user"])
	assert.Equal(t, "0.1.0-1c5372a", got["_iamhero"].(map[string]any)["plugin_version"])
}

func TestBuildEventBody_ShrinksHugeStrings(t *testing.T) {
	cfg := testCfg(t, "")
	big := strings.Repeat("x", 20*1024)
	var parts []string
	for i := 0; i < 20; i++ {
		parts = append(parts, `"`+big+`"`)
	}
	body := BuildEventBody(context.Background(), cfg, []byte(`{"session_id":"s3","hook_event_name":"Stop","a":[`+strings.Join(parts, ",")+`]}`))
	require.NotNil(t, body)
	assert.Less(t, len(body), maxEventBody)
}

func TestMachineLabel(t *testing.T) {
	assert.Equal(t, "ab", machineLabel("a\r\nb"))
	assert.Len(t, machineLabel(strings.Repeat("z", 100)), 64)
	assert.NotContains(t, machineLabel(""), ".")
	assert.NotEmpty(t, machineLabel(""))
}

func TestLoadConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("IAMHERO_HOOK_DISABLED", "")
	t.Setenv("IAMHERO_HOOK_TOKEN", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("IAMHERO_URL", "")
	_, ok := LoadConfig()
	assert.False(t, ok, "no token")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".config", "iamhero"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".config", "iamhero", "hook-token"), []byte("abc.DEF-1_2 \nsecond line\n"), 0o600))
	cfg, ok := LoadConfig()
	require.True(t, ok)
	assert.Equal(t, "abc.DEF-1_2", cfg.Token)
	assert.Equal(t, "https://iamhero.dev", cfg.BaseURL)
	assert.Equal(t, filepath.Join(home, ".cache", "iamhero-hook"), cfg.StateDir)
	t.Setenv("IAMHERO_HOOK_TOKEN", "bad token;")
	_, ok = LoadConfig()
	assert.False(t, ok, "bad token format")
	t.Setenv("IAMHERO_HOOK_TOKEN", "good")
	t.Setenv("IAMHERO_HOOK_DISABLED", "1")
	_, ok = LoadConfig()
	assert.False(t, ok, "disabled")
}

func TestRecordSessionForChannel(t *testing.T) {
	tree := map[int]struct {
		comm string
		ppid int
	}{100: {"/bin/zsh", 90}, 90: {"/usr/bin/node", 80}, 80: {"/opt/claude", 1}}
	orig := procInfo
	t.Cleanup(func() { procInfo = orig })
	procInfo = func(pid int) (string, int, bool) { p, ok := tree[pid]; return p.comm, p.ppid, ok }

	dir := t.TempDir()
	RecordSessionForChannel(dir, 100, []byte(`{"hook_event_name":"SessionStart","session_id":"abc-123_x"}`))
	b, err := os.ReadFile(filepath.Join(dir, "claude-80.session"))
	require.NoError(t, err)
	assert.Equal(t, "abc-123_x\n", string(b))

	cases := map[string]string{
		"other event": `{"hook_event_name":"Stop","session_id":"abc"}`,
		"bad id":      `{"hook_event_name":"SessionStart","session_id":"a/../b"}`,
		"not json":    `x`,
		"missing sid": `{"hook_event_name":"SessionStart"}`,
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			RecordSessionForChannel(d, 100, []byte(p))
			ents, _ := os.ReadDir(d)
			assert.Empty(t, ents)
		})
	}
	t.Run("no claude ancestor", func(t *testing.T) {
		tree[80] = struct {
			comm string
			ppid int
		}{"/bin/launchd", 1}
		defer func() {
			tree[80] = struct {
				comm string
				ppid int
			}{"/opt/claude", 1}
		}()
		d := t.TempDir()
		RecordSessionForChannel(d, 100, []byte(`{"hook_event_name":"UserPromptSubmit","session_id":"s"}`))
		ents, _ := os.ReadDir(d)
		assert.Empty(t, ents)
	})
}

func TestEndToEnd_EventAndTranscript(t *testing.T) {
	var mu sync.Mutex
	got := map[string][]byte{}
	hdr := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path], hdr[r.URL.Path] = b, r.Header.Clone()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "sess9.jsonl")
	require.NoError(t, os.WriteFile(tr, []byte(`{"type":"user","timestamp":"2026-01-01T10:00:00Z","message":{"role":"user","content":"hi token=abc123"}}`+"\n"), 0o600))
	payload, _ := json.Marshal(map[string]any{"session_id": "sess9", "hook_event_name": "Stop", "transcript_path": tr, "cwd": cfg.Cwd})

	r, w, err := os.Pipe()
	require.NoError(t, err)
	oldOut := os.Stdout
	os.Stdout = w
	t.Setenv(bgEnv, "1")
	t.Setenv("IAMHERO_HOOK_DISABLED", "")
	t.Setenv("IAMHERO_HOOK_TOKEN", cfg.Token)
	t.Setenv("IAMHERO_URL", srv.URL)
	t.Setenv("IAMHERO_MACHINE", "m1")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	code := Main(context.Background(), strings.NewReader(string(payload)))
	os.Stdout = oldOut
	require.NoError(t, w.Close())
	out, _ := io.ReadAll(r)
	assert.Equal(t, 0, code)
	assert.Empty(t, out, "the hook prints nothing")

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "Bearer tok", hdr[eventURLPath].Get("Authorization"))
	assert.Equal(t, "m1", hdr[eventURLPath].Get("X-Machine"))
	assert.Empty(t, hdr[eventURLPath].Get("Content-Encoding"))
	var ev map[string]any
	require.NoError(t, json.Unmarshal(got[eventURLPath], &ev))
	assert.Equal(t, "sess9", ev["session_id"])
	assert.Contains(t, ev, "_iamhero")

	assert.Equal(t, "gzip", hdr[transcriptURLPath].Get("Content-Encoding"))
	zr, err := gzip.NewReader(strings.NewReader(string(got[transcriptURLPath])))
	require.NoError(t, err)
	raw, _ := io.ReadAll(zr)
	var body struct {
		SessionID string
		Turns     []map[string]any
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body.Turns, 1)
	assert.Equal(t, "hi [REDACTED]", body.Turns[0]["text"])
}

func TestPluginVersion_FromPluginRoot(t *testing.T) {
	assert.Equal(t, "0.1.0-1c5372a", PluginVersion("/Users/x/.claude/plugins/cache/iamhero/iamhero/0.1.0-1c5372a"))
	assert.Equal(t, "0.1.0-1c5372a", PluginVersion("/a/iamhero/0.1.0-1c5372a/"))
	assert.Empty(t, PluginVersion(""))
	assert.Empty(t, PluginVersion("/a/my plugin dir"))
}
