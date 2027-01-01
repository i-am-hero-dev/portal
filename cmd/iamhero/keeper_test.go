package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
)

func TestKeepCommandWritesJournal(t *testing.T) {
	// Keep the Unix socket path short on macOS.
	root, err := os.MkdirTemp("/tmp", "ihk")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(root)) })
	dir := filepath.Join(root, "run")

	code := run(context.Background(), []string{"keep", "-dir", dir, "-linger", "1ms", "--", "/bin/echo", "keeper output"}, io.Discard)
	require.Zero(t, code)

	records, err := keeper.ReadJournal(dir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(records), 2)
	require.Equal(t, keeper.KindOut, records[0].Kind)
	require.Equal(t, "keeper output", records[0].Line)
	require.Equal(t, keeper.KindExit, records[len(records)-1].Kind)
}
