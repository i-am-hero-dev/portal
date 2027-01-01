package runnercli

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// No review and no verify of work that had no services.
func TestUnserved_OnlyTheAgentRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "go.mod"), "module x\n")
	a := &autoRun{unserved: true, r: &proto.Run{Pipeline: reviewPipeline}, f: Folders{Repos: []string{dir}}}
	name, plans, err := a.graph(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, autoPipeline, name)
	require.Empty(t, plans)
	code, why := a.ended(3, "")
	require.Equal(t, 3, code, "a failed agent keeps its own exit")
	require.Empty(t, why)
}
