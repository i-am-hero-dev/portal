package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// A run gets its own cache folder, a copy of the shared cache; writing the
// copy leaves the shared cache as it was, and cleanup removes the copy.
func TestRunGoCache_CopiesSharedAndCleansUp(t *testing.T) {
	data := t.TempDir()
	shared := sharedGoCache(data)
	require.NoError(t, os.MkdirAll(filepath.Join(shared, "ab"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(shared, "ab", "x-a"), []byte("entry"), 0o600))

	dir, drop, err := runGoCache(context.Background(), data, runA, nil)
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(dir, "build", "ab", "x-a")) //nolint:gosec // test file
	require.NoError(t, err)
	require.Equal(t, "entry", string(got))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "build", "ab", "x-a"), []byte("planted"), 0o600))
	got, err = os.ReadFile(filepath.Join(shared, "ab", "x-a")) //nolint:gosec // test file
	require.NoError(t, err)
	require.Equal(t, "entry", string(got), "the run writes its copy, never the shared cache")

	drop()
	_, err = os.Stat(dir)
	require.True(t, os.IsNotExist(err))
}

// No shared cache yet: the run starts with an empty folder.
func TestRunGoCache_EmptyWithoutShared(t *testing.T) {
	dir, drop, err := runGoCache(context.Background(), t.TempDir(), runA, nil)
	require.NoError(t, err)
	defer drop()
	entries, err := os.ReadDir(filepath.Join(dir, "build"))
	require.NoError(t, err)
	require.Empty(t, entries)
	require.DirExists(t, filepath.Join(dir, "tmp"))
}

// The run's cache is mounted writable at GOCACHE inside the box.
func TestAgentRun_SandboxMountsRunGoCache(t *testing.T) {
	a := &AgentRun{
		Run: &proto.Run{ID: runA, MCPToken: "ihrt_x"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(),
		Endpoint: HostEndpoint{Base: "https://gateway.example.com", Key: "k"}, HubURL: "https://iamhero.dev", GoCache: "/data/gocache/runs/x",
	}
	sb, _, _, err := a.sandboxSpec()
	require.NoError(t, err)
	require.Contains(t, sb.Mounts, transport.Mount{HostPath: "/data/gocache/runs/x", Target: "/gocache", Writable: true})
	require.Contains(t, sb.Env, "GOCACHE=/gocache/build")
	require.Contains(t, sb.Env, "GOTMPDIR=/gocache/tmp")
}
