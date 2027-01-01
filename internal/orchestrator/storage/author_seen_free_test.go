//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A session whose turn ended and that a message still reaches has seen an
// assignment that says so, is free, and is the author of the commit it reported
// while it held the task.
func TestEvents_SeenFreeAndTheAuthorOfABack(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "alice")
	now, project, sha := utc.Now(), bson.NewObjectID(), strings.Repeat("a", 40)
	add := func(collection string, doc any) {
		_, err := ses.Collection(collection).InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	add("agent_sessions", bson.M{"tenantID": "alice", "sessionID": "one", "endedAt": now, "lastEventAt": now, "lastHook": "Stop", "channelSeenAt": now})
	events := storage.NewEvents(ses)

	handed := func(seenAt *time.Time) *taskmodel.Assignment {
		return &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", MessageID: bson.NewObjectID().Hex(), AssignedAt: now, ExpiresAt: now.Add(time.Hour), SeenAt: seenAt}
	}
	seen, err := events.Seen(ctx, handed(&now), []string{"one"}, now)
	require.NoError(t, err)
	assert.True(t, seen)
	seen, err = events.Seen(ctx, handed(nil), []string{"one"}, now)
	require.NoError(t, err)
	assert.False(t, seen, "no word of it")
	seen, err = events.Seen(ctx, handed(&now), nil, now)
	require.NoError(t, err)
	assert.False(t, seen, "the session gets no tasks in the project")

	free, err := events.Free(ctx, []string{"one", "unknown"}, now)
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, free)

	task := bson.NewObjectID()
	add("tasks", bson.M{"_id": task, "tenantID": "alice", "projectID": project, "key": "DEMO-1", "status": taskmodel.StatusTodo})
	add("agent_session_tasks", bson.M{"tenantID": "alice", "sessionID": "one", "taskID": task, "from": now.Add(-30 * time.Minute), "to": now.Add(-20 * time.Minute)})
	add("task_comments", &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: "alice", TaskID: task, CreatedAt: now.Add(-21 * time.Minute), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha}}}})
	at := now.Add(-10 * time.Minute)
	add("task_comments", &taskmodel.Comment{ID: bson.NewObjectIDFromTimestamp(at), TenantID: "alice", TaskID: task, CreatedAt: at, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha}})
	backs, err := events.Backs(ctx, []bson.ObjectID{task}, []string{"one"}, now)
	require.NoError(t, err)
	require.NotNil(t, backs[task])
	assert.Equal(t, "one", backs[task].SessionID)
	assert.Equal(t, orchmodel.AuthorFree, backs[task].State)
}

// A task in progress whose claim is gone is nobody's: the next look can hand it out.
func TestEvents_Nobody_AReleasedTask(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "alice")
	now, project := utc.Now(), bson.NewObjectID()
	_, err := ses.Collection("projects").InsertOne(ctx, bson.M{"_id": project, "tenantID": "alice", "key": "DEMO", "status": "active"})
	require.NoError(t, err)
	add := func(key string, claim *taskmodel.Claim) {
		_, err := ses.Collection("tasks").InsertOne(ctx, &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: project, Key: key, Status: taskmodel.StatusInProgress, Claim: claim, CreatedAt: now})
		require.NoError(t, err)
	}
	add("DEMO-1", nil)
	add("DEMO-2", &taskmodel.Claim{ActorID: "tok#7-200-6", ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)})
	free, err := storage.NewEvents(ses).Nobody(ctx, project, now)
	require.NoError(t, err)
	require.Len(t, free, 1)
	assert.Equal(t, "DEMO-1", free[0].TaskKey)
}
