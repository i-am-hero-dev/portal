package dockertool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A test binary is a user of the shared servers for as long as it lives, whoever started it.
func TestFromPool_IsAUserOfTheServers(t *testing.T) {
	good := func(string, string) error { return nil }
	if os.Getenv("TEST_POOL_USER") == "1" {
		require.Equal(t, "mongodb://shared", FromPool("mongo", good))
		require.Equal(t, "mongodb://shared", FromPool("mongo", good), "one note is enough")
		_, err := os.Stdout.WriteString("uses it\n")
		require.NoError(t, err)
		_, _ = os.Stdin.Read(make([]byte, 1)) //nolint:errcheck // until it is killed
		return
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"1.mongo": "mongodb://shared\n", gateFile: "", "idle": "1"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$") //nolint:gosec // this test binary
	cmd.Env = append(os.Environ(), "TEST_POOL_USER=1", PoolEnv+"="+dir)
	_, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	said := make([]byte, 64)
	n, err := out.Read(said)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(string(said[:n]), "uses it"), string(said[:n]))

	require.NoFileExists(t, filepath.Join(dir, "idle"))
	runs, err := filepath.Glob(filepath.Join(dir, "run.*"))
	require.NoError(t, err)
	require.Len(t, runs, 1)
	run, err := os.Open(runs[0])
	require.NoError(t, err)
	defer run.Close() //nolint:errcheck // only read
	require.Error(t, lockWithin(run, 0), "it lives")
	require.NoError(t, cmd.Process.Kill())
	require.Error(t, cmd.Wait())
	require.NoError(t, lockWithin(run, 0), "it is over")
}

// What cannot be noted is not used: the servers may be ended at any time.
func TestFromPool_NotWithoutANote(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(PoolEnv, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "1.mongo"), []byte("mongodb://shared"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, gateFile), 0o700))
	require.Empty(t, FromPool("mongo", func(string, string) error { return nil }))
}
