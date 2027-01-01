package hookcli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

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
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("mcp__plugin_iamhero_iamhero__claim_task")), "the plugin's claim bypasses too")
	assert.NotNil(t, BuildEventBody(ctx, cfg, []byte(`{"session_id":"s1","hook_event_name":"UserPromptSubmit"}`)), "other events are never throttled")
	state := filepath.Join(cfg.StateDir, "iamhero-hook-s1.ts")
	old := utc.Now().Add(-time.Minute)
	require.NoError(t, os.Chtimes(state, old, old))
	assert.NotNil(t, BuildEventBody(ctx, cfg, post("Bash")), "after the window it goes again")
}
