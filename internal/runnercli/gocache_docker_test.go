package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The box is found again by its name alone: the run and the removal must agree, and a
// starting runner removes the one an earlier runner left. docker is a script here.
func TestWarmBox_NamedAndRemovedAtStart(t *testing.T) {
	bin, data := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "args")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), //nolint:gosec // a test script
		[]byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	err := Serve(context.Background(), (&fakeHub{err: ErrRevoked}).mock(t), "v",
		&Config{DataDir: data, MaxRuns: 1}, fakeDoctor(50, nil), zap.NewNop())
	require.ErrorIs(t, err, ErrRevoked)
	require.NoError(t, dockerWarmBuild(data, t.TempDir())(context.Background(), data, data, data))

	got, err := os.ReadFile(log) //nolint:gosec // test file
	require.NoError(t, err)
	require.Contains(t, string(got), "rm -f "+warmBoxName(data))
	require.Contains(t, string(got), "run --rm --name "+warmBoxName(data)+" ")
}
