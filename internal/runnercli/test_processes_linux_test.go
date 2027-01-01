package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestParentOf(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stat   string
		parent int
		live   bool
	}{
		"a program":              {stat: "12 (node) S 7 12 12 0", parent: 7, live: true},
		"a name like the fields": {stat: "12 (x) S 99 (y) R 7 12", parent: 7, live: true},
		"ended":                  {stat: "12 (sh) Z 7 12 12 0"},
		"gone":                   {},
	} {
		parent, live := parentOf([]byte(tc.stat))
		assert.Equal(t, tc.live, live, name)
		assert.Equal(t, tc.parent, parent, name)
	}
}

// What cannot be read is no text of the process, and the log says of which one and what.
func TestTestProcesses_AFieldThatCannotBeRead(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zap.DebugLevel)
	p := &testProcesses{log: zap.New(core)}
	dir := filepath.Join(t.TempDir(), "12")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cmdline"), []byte("node\x00a b\x00"), 0o600))
	assert.Equal(t, []string{"node", "a b"}, p.texts(dir, "cmdline"))
	assert.Zero(t, logs.Len())
	assert.Empty(t, p.texts(dir, "environ"))
	require.Equal(t, 1, logs.Len())
	said := logs.All()[0].ContextMap()
	assert.Equal(t, "12", said["pid"])
	assert.Equal(t, "environ", said["field"])
	assert.Contains(t, said["error"], "no such file")
}
