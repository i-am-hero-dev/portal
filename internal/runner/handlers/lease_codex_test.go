package handlers_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// The whole way of codexOnly: the real client, route and service.
func TestDirectClient_ARequestForCodexAloneLeavesOtherRunsQueued(t *testing.T) {
	d, ctx := newDirectRig(t), context.Background()
	_, err := d.client.Hello(ctx, &proto.Hello{Pipelines: []string{model.SessionPipeline, model.CodexPipeline}})
	require.NoError(t, err)
	queued := func(taskID bson.ObjectID, pipeline string, at time.Time) bson.ObjectID {
		r := &model.Run{TenantID: "alice", TaskID: taskID, TaskKey: d.task.Key, Mode: model.ModeAuto, Pipeline: pipeline, State: model.RunQueued, CreatedAt: at, UpdatedAt: at}
		require.NoError(t, lastRuns.Create(ctx, r))
		return r.ID
	}
	claude := queued(bson.NewObjectID(), model.SessionPipeline, utc.Now().Add(-time.Minute))
	review := queued(d.task.ID, model.CodexPipeline, utc.Now())

	got, err := d.client.Lease(ctx, true)

	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, review.Hex(), got.ID)
	require.Equal(t, model.RunQueued, d.run(claude).State)
}
