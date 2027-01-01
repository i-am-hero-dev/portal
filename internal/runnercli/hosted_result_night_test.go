//go:build night

package runnercli

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHostedResult_FilesOfACopy(t *testing.T) {
	e := newCopyEnv(t)
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	put(t, filepath.Join(folder, outDirName, "report.md"), "found")
	require.Empty(t, e.pool.closeWork(t.Context(), r.ID, true), "git does not see the result folder")
	e.ends(r, id, true)
	require.Equal(t, map[string]string{"report.md": "found"}, e.files)
	require.Equal(t, []int{1, 1}, []int{e.handovers, e.noCommits})
	require.NoDirExists(t, folder)
}

func TestHostedResult_AFileThatDidNotArriveStays(t *testing.T) {
	e := newCopyEnv(t)
	e.refuseFile = true
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	put(t, filepath.Join(folder, outDirName, "report.md"), "found")
	e.ends(r, id, true)
	require.Zero(t, e.handovers)
	require.FileExists(t, filepath.Join(folder, outDirName, "report.md"))
}
