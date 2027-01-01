package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLocalAgentLog_WritesTimedLines(t *testing.T) {
	dir := t.TempDir()
	l := newLocalAgentLog(dir, "HERO-1", "run1", zap.NewNop())
	require.NotNil(t, l)
	l.Write("$ go build ./...\n")
	l.Write("ok\n")

	b, err := os.ReadFile(filepath.Join(dir, "logs", "HERO-1-run1.log"))
	require.NoError(t, err)
	require.Regexp(t, `^\d\d:\d\d:\d\d \$ go build \./\.\.\.\n\d\d:\d\d:\d\d ok\n$`, string(b))
}

func TestLocalAgentLog_NilIsSafe(t *testing.T) {
	var l *localAgentLog
	l.Write("x")
	done := make(chan struct{})
	close(done)
	l.watch(done, "HERO-1")
}
