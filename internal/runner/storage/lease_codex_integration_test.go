//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// A request for Codex alone takes no older run of another kind, also not one without a pipeline.
func TestRunStorage_OldestQueuedForCodexAlone(t *testing.T) {
	runs, now := runsOnOwnDatabase(t), utc.Now()
	for i, kind := range [][2]string{
		{model.ModeHandsOn, ""}, {model.ModeAuto, ""}, {model.ModeAuto, model.SessionPipeline}, {model.ModeAuto, model.CodexPipeline},
	} {
		r := queuedRun(now.Add(time.Duration(i) * time.Second))
		r.TaskID, r.Mode, r.Pipeline = bson.NewObjectID(), kind[0], kind[1]
		require.NoError(t, runs.Create(t.Context(), r))
	}
	rn := &model.Runner{Status: model.Status{Pipelines: []string{model.DefaultPipeline, model.SessionPipeline, model.CodexPipeline}}}
	modes, pipelines, can := model.LeaseFilter(rn, true)
	require.True(t, can)

	got, err := runs.OldestQueued(t.Context(), "alice", "alice", bson.NewObjectID(), modes, pipelines, true, true)

	require.NoError(t, err)
	require.Equal(t, model.CodexPipeline, got.Pipeline)
}
