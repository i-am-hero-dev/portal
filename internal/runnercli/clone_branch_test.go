package runnercli

import (
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// endsBeside ends a first session that left work beside the task's branch.
func (e *copyEnv) endsBeside(r *proto.Run, id, folder string) {
	e.t.Helper()
	e.ends(r, id, true)
	require.DirExists(e.t, folder, "work beside the branch keeps the copy")
	e.deliveries, e.handovers = nil, 0
}
