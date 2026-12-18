package hookcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func piEvent(sid, cwd string) []byte {
	return []byte(`{"session_id":"` + sid + `","hook_event_name":"UserPromptSubmit","cwd":"` + cwd + `","prompt":"p"}`)
}

// An empty or missing allowlist sends no Pi event; a folder outside the list
// is dropped, one inside goes; Claude events are not affected.
func TestPiDenied_EmptyListAndOutsideFolder(t *testing.T) {
	allow := filepath.Join(t.TempDir(), "pi-allow")

	assert.True(t, piDenied(piEvent("pi-a", "/w/app"), allow), "missing list allows nothing")
	require.NoError(t, os.WriteFile(allow, []byte("\n# none\n"), 0o600))
	assert.True(t, piDenied(piEvent("pi-a", "/w/app"), allow), "empty list allows nothing")

	require.NoError(t, os.WriteFile(allow, []byte("/w/app\n"), 0o600))
	assert.False(t, piDenied(piEvent("pi-a", "/w/app/sub"), allow))
	assert.True(t, piDenied(piEvent("pi-a", "/w/app2"), allow), "whole path elements")
	assert.True(t, piDenied(piEvent("pi-a", "/other"), allow))
	assert.True(t, piDenied(piEvent("pi-a", ""), allow), "no cwd is not allowed")

	assert.False(t, piDenied(piEvent("claude-session", "/other"), allow), "only pi- sessions are gated")
}

// A disallow while Pi runs takes effect on the very next event.
func TestPiDenied_DisallowDuringRun(t *testing.T) {
	allow := filepath.Join(t.TempDir(), "pi-allow")
	require.NoError(t, os.WriteFile(allow, []byte("/w/app\n"), 0o600))
	ev := piEvent("pi-a", "/w/app")
	assert.False(t, piDenied(ev, allow))

	require.NoError(t, os.WriteFile(allow, nil, 0o600))
	assert.True(t, piDenied(ev, allow))
}

// Main itself sends nothing for a denied Pi event (no HOME list at all).
func TestMain_PiEventOutsideAllowlistIsDropped(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	assert.True(t, piDeniedForHome(piEvent("pi-a", "/w/app")))
}
