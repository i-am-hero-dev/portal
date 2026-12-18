package hookcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// The event carries Claude Code's name of the session, found by session id
// among the session files of running claude processes.
func TestBuildEventBody_SendsSessionName(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "100.json"), []byte(`{"sessionId":"other","name":"Not this"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "200.json"), []byte(`{"sessionId":"s1","name":" Fix login ","nameSource":"auto"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "300.json"), []byte(`not json`), 0o600))
	cfg := testCfg(t, "")
	cfg.SessionsDir = dir

	body := BuildEventBody(context.Background(), cfg, []byte(`{"session_id":"s1","hook_event_name":"UserPromptSubmit"}`))
	require.NotNil(t, body)
	var got struct {
		Ctx map[string]any `json:"_iamhero"`
	}
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, "Fix login", got.Ctx["session_name"])

	assert.Empty(t, SessionName(dir, "missing"))
	assert.Empty(t, SessionName("", "s1"))
}

// A leftover file of an earlier process with the same session id loses to
// the newest one, and many stale files do not stop the lookup.
func TestSessionName_NewestFileWins(t *testing.T) {
	dir := t.TempDir()
	old := utc.Now().Add(-time.Hour)
	for i := range 250 {
		p := filepath.Join(dir, fmt.Sprintf("%d.json", 1000+i))
		require.NoError(t, os.WriteFile(p, []byte(`{"sessionId":"x"}`), 0o600))
		require.NoError(t, os.Chtimes(p, old, old))
	}
	stale := filepath.Join(dir, "1.json")
	require.NoError(t, os.WriteFile(stale, []byte(`{"sessionId":"s1","name":"Old"}`), 0o600))
	require.NoError(t, os.Chtimes(stale, old, old))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "9.json"), []byte(`{"sessionId":"s1","name":"New"}`), 0o600))
	assert.Equal(t, "New", SessionName(dir, "s1"))
}
