package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestGatewayBuildChecksums(t *testing.T) {
	for name, expected := range map[string]string{"go.mod": gatewayModule + " " + gatewayVersion, "go.sum": gatewaySums} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		require.NoError(t, err)
		require.Contains(t, string(data), expected)
	}
}

func TestGatewayBuildDoctor(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("CACHE_DIR", dir)
	cfg := &Config{AgentSandbox: SandboxApple, DataDir: dir}
	tool := filepath.Join(dir, "container")
	require.NoError(t, os.WriteFile(tool, []byte(`#!/bin/sh
if [ "$1" = image ]; then test -f "$CACHE_DIR/ready"; exit $?; fi
test "$1" = build && test -f Dockerfile && test -f go.sum && test -f go.mod || exit 2
echo build >> "$CACHE_DIR/count"
test -f "$CACHE_DIR/retry" || exit 1
: > "$CACHE_DIR/ready"
`), 0600))
	require.NoError(t, os.Chmod(tool, 0700))
	d := NewDoctor()
	ctx := t.Context()
	require.Error(t, ensureGateway(ctx, SandboxApple, dir, GatewayImage))
	require.Equal(t, model.CheckFail, d.gatewayCheck(ctx, cfg).Level)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "retry"), nil, 0600))
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- ensureGateway(ctx, SandboxApple, dir, GatewayImage) }()
	}
	for range 2 {
		require.NoError(t, <-results)
	}
	require.Equal(t, model.CheckOK, d.gatewayCheck(ctx, cfg).Level)
	count, err := os.ReadFile(filepath.Join(dir, "count"))
	require.NoError(t, err)
	require.Equal(t, "build\nbuild\n", string(count))
}
