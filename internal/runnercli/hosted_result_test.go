package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func put(t *testing.T, file, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(file, []byte(text), 0o600))
}

func scratchSession(t *testing.T, e *copyEnv) (r *proto.Run, folder, id string) {
	t.Helper()
	r = &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 7, Mode: model.ModeAuto, TaskKey: "DEMO-1", MCPToken: "fixture"}
	folder, err := e.loop.hostedFolder(proto.WithLeaseEpoch(t.Context(), 7), r)
	require.NoError(t, err)
	return r, folder, e.session(r, folder)
}

func TestHostedResult_WithoutARepo(t *testing.T) {
	e := newCopyEnv(t)
	r, folder, id := scratchSession(t, e)
	put(t, filepath.Join(folder, "prices.csv"), "a,1")
	e.ends(r, id, true)
	require.Equal(t, map[string]string{"prices.csv": "a,1"}, e.files)
	require.Equal(t, []int{1, 1}, []int{e.handovers, e.noCommits})
	require.Equal(t, model.RunCleaned, e.cleaned.State)
}

func TestHostedResult_AnUnfinishedSessionHandsNothingOver(t *testing.T) {
	e := newCopyEnv(t)
	r, folder, id := scratchSession(t, e)
	put(t, filepath.Join(folder, "prices.csv"), "a,1")
	e.ends(r, id, false)
	require.Empty(t, e.files)
	require.Zero(t, e.handovers)
}

func TestWorksForResult(t *testing.T) {
	require.True(t, worksForResult(&proto.Run{Mode: model.ModeAuto}))
	for name, r := range map[string]*proto.Run{
		"orchestrator":      {Mode: model.ModeAuto, Orchestrator: true},
		"review":            {Mode: model.ModeAuto, Review: &proto.ReviewJob{}},
		"review of an epic": {Mode: model.ModeAuto, ReviewTasks: []string{"DEMO-2"}},
		"Codex":             {Mode: model.ModeAuto, Pipeline: model.CodexPipeline},
		"a person's folder": {Mode: model.ModeAuto, Start: &proto.Start{Folder: "/srv/app"}},
	} {
		require.False(t, worksForResult(r), name)
	}
}
