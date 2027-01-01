package runnercli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/testfiles"
)

// Which calls count as lost. Skipped where node is not installed.
func TestLostCall_Script(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	const script = "testdata/lostcall/script_test.mjs"
	testfiles.Reads(t, script, "lost_call.mjs")
	out, err := exec.CommandContext(t.Context(), node, "--test", script).CombinedOutput() //nolint:gosec // fixed binary and a fixed repo file
	require.NoError(t, err, string(out))
}

// A crash of the runner leaves only the settings of an orchestrator behind.
func TestDropLeft_SettingsOfAnOrchestrator(t *testing.T) {
	data := t.TempDir()
	left, busy := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	for _, run := range []string{left, busy} {
		_, err := lostCallSettings(settingsDir(data, run))
		require.NoError(t, err)
	}
	pool := &keeperPool{}
	pool.busy.Store(busy, true)
	<-pool.dropLeft(data, zap.NewNop())
	require.NoDirExists(t, settingsDir(data, left))
	require.DirExists(t, settingsDir(data, busy))
}

func TestLostCallSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's a run.settings")
	for range 2 { // a retry writes them again
		path, err := lostCallSettings(dir)
		require.NoError(t, err)
		raw, err := os.ReadFile(path) //nolint:gosec // written above
		require.NoError(t, err)
		var got struct {
			Hooks map[string][]struct {
				Hooks []struct{ Type, Command string }
			}
		}
		require.NoError(t, json.Unmarshal(raw, &got))
		require.Len(t, got.Hooks, 1, "only the end of a turn")
		require.Equal(t, "command", got.Hooks["Stop"][0].Hooks[0].Type)
		out, err := exec.CommandContext(t.Context(), "sh", "-c", "set -- "+got.Hooks["Stop"][0].Hooks[0].Command+`; test -f "$2" && echo "$1 $3"`).Output() //nolint:gosec // the command under test
		require.NoError(t, err)
		require.Equal(t, "node stop\n", string(out))
	}
}
