package hookcli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProc(t *testing.T) {
	for line, want := range map[string]proc{
		"  3892 ttys011  claude\n":    {3892, "ttys011", "claude"},
		"1 ?? /bin/zsh":               {1, "", "zsh"},
		"1 ? -bash":                   {1, "", "bash"},
		"7 pts/3 /opt/My App/bin/run": {7, "pts/3", "run"},
	} {
		got, ok := parseProc(line)
		require.True(t, ok, line)
		assert.Equal(t, want, got, line)
	}
	for _, line := range []string{"", "1 ??", "x ?? zsh"} {
		_, ok := parseProc(line)
		assert.False(t, ok, line)
	}
}

func TestSessionProcess(t *testing.T) {
	tree := map[int]proc{
		50: {40, "ttys011", "sh"}, 40: {30, "ttys011", "claude"}, 30: {1, "", "herdr-core"},
		60: {61, "", "node"}, 61: {60, "", "node"}, // no claude above, and no end
		70: {99, "", "claude"}, // its parent is gone
	}
	real := readProc
	t.Cleanup(func() { readProc = real })
	readProc = func(_ context.Context, pid int) (proc, bool) { p, ok := tree[pid]; return p, ok }
	t.Setenv("TERM_PROGRAM", "acmeterm")
	t.Setenv("HC_TERMINAL_ID", "t7")

	want := map[string]any{"pid": 40, "tty": "ttys011", "app": "acmeterm", "parent": "herdr-core", "herdr": "t7"}
	assert.Equal(t, want, sessionProcess(context.Background(), []string{"50"}), "through the shell of the hook")
	assert.Equal(t, want, sessionProcess(context.Background(), []string{"12345", "x", "40"}), "that shell has ended")
	assert.Nil(t, sessionProcess(context.Background(), []string{"60"}))
	assert.Nil(t, sessionProcess(context.Background(), nil))

	t.Setenv("HC_TERMINAL_ID", "t7; rm -rf x")
	got := sessionProcess(context.Background(), []string{"70"})
	assert.Equal(t, map[string]any{"pid": 70, "tty": "", "app": "acmeterm"}, got, "no parent, and no id that is not one")
}

func TestSessionProcess_RealPS(t *testing.T) {
	_, ok := readProc(context.Background(), 1)
	assert.True(t, ok, "ps answers in the format that is read")
}
