//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// What the start of the hub settles: the open tasks of every tenant that are on
// hold, in review or have something to wait for.
func TestFindMayBeHeldAnywhere(t *testing.T) {
	t.Parallel()
	ses, ctx := dockermongo.OwnDatabase(t), context.Background()
	add := func(who, key, status string, more bson.M) {
		doc := bson.M{"tenantID": who, "key": key, "status": status}
		for k, v := range more {
			doc[k] = v
		}
		_, err := ses.Collection("tasks").InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	dep := bson.M{"dependsOn": bson.A{bson.NewObjectID()}}
	add("acme", "DEMO-1", "in_progress", nil)
	add("acme", "DEMO-2", "todo", dep)
	add("acme", "DEMO-3", "in_progress", bson.M{"questions": bson.A{bson.M{"id": "Q1"}}})
	add("acme", "DEMO-4", "done", dep)
	add("acme", "DEMO-5", "someday", dep)
	add("acme", "DEMO-6", "review", nil)
	add("acme", "DEMO-7", "review", bson.M{"heldBy": bson.M{"kind": "deploy"}})
	add("acme", "DEMO-8", "in_progress", bson.M{"statusHistory": bson.A{bson.M{"to": "review"}}})
	add("acme", "DEMO-9", "hold", nil)
	add("acme", "DEMO-10", "hold", bson.M{"deletedAt": utc.Now()})
	add("other", "SHOP-1", "custom", bson.M{"heldBy": bson.M{"kind": "other"}})

	list, err := storage.NewMongoStorage(ses, zap.NewNop()).FindMayBeHeldAnywhere(ctx)
	require.NoError(t, err)
	got := map[string]int{}
	for _, row := range list {
		got[row.TenantID]++
		assert.False(t, row.ID.IsZero())
	}
	assert.Equal(t, map[string]int{"acme": 6, "other": 1}, got, "DEMO-2, 3, 6, 7, 8, 9 and SHOP-1")
}

// What the daily look at merged tasks reads: every tenant's tasks in review or on hold,
// with the pull requests that their questions ask to merge.
func TestFindMayCloseAnywhere(t *testing.T) {
	ses, ctx := dockermongo.OwnDatabase(t), context.Background()
	ids := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()}
	ask := bson.A{bson.M{"id": "Q1", "text": "Merge it?", "mergePR": bson.M{"repo": "acme/app", "number": 12}}}
	for i, row := range []bson.M{
		{"tenantID": "acme", "status": "review"},
		{"tenantID": "other", "status": "hold", "questions": ask},
		{"tenantID": "acme", "status": "in_progress"},
		{"tenantID": "acme", "status": "done"},
		{"tenantID": "acme", "status": "review", "deletedAt": utc.Now()},
	} {
		row["_id"], row["number"] = ids[i], i+1
		_, err := ses.Collection("tasks").InsertOne(ctx, row)
		require.NoError(t, err)
	}
	list, err := storage.NewMongoStorage(ses, zap.NewNop()).FindMayCloseAnywhere(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, []bson.ObjectID{ids[0], ids[1]}, []bson.ObjectID{list[0].ID, list[1].ID})
	assert.Equal(t, []string{"acme", "other"}, []string{list[0].TenantID, list[1].TenantID})
	require.Len(t, list[1].Questions, 1)
	assert.Equal(t, &model.PullRef{Repo: "acme/app", Number: 12}, list[1].Questions[0].MergePR)
	assert.True(t, list[1].Questions[0].Open())
}

// A person who left holds nothing and is assigned nothing; others keep theirs.
func TestTasksOfAPersonWhoLeft(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t), zap.NewNop())
	ctx, now := tenant.Set(context.Background(), "team"), utc.Now()
	bob, alice := "bob", "alice"
	add := func(key, assignee, holder string) *model.Task {
		row := &model.Task{TenantID: "team", ProjectID: bson.NewObjectID(), Key: key, Title: key, Status: model.StatusInProgress, AssigneeID: &assignee}
		require.NoError(t, store.Create(ctx, row))
		ok, err := store.SetClaim(ctx, row.ID, &model.Claim{ActorID: "tok-" + holder, ActorType: "agent", OwnerID: holder, ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}, now)
		require.NoError(t, err)
		require.True(t, ok)
		return row
	}
	his, hers := add("DEMO-1", bob, bob), add("DEMO-2", alice, alice)
	ids := func(rows []*model.Task, err error) (out []bson.ObjectID) {
		require.NoError(t, err)
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	claimed, err := store.ClaimedFor(ctx, bob, now)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	assert.Equal(t, his.ID, claimed[0].ID)
	assert.Equal(t, "tok-bob", claimed[0].Claim.ActorID, "what releases this very claim")
	assert.Equal(t, now.UnixMilli(), claimed[0].Claim.ClaimedAt.UnixMilli())
	assert.Equal(t, []bson.ObjectID{his.ID}, ids(store.AssignedTo(ctx, bob)))
	ok, err := store.Unassign(ctx, hers.ID, bob)
	require.NoError(t, err)
	assert.False(t, ok, "it is somebody else's")
	ok, err = store.Unassign(ctx, his.ID, bob)
	require.NoError(t, err)
	assert.True(t, ok)
	got, err := store.FindByID(ctx, his.ID)
	require.NoError(t, err)
	assert.Nil(t, got.AssigneeID)
	assert.Equal(t, "DEMO-1", got.Title, "the task stays")
	assert.Empty(t, ids(store.AssignedTo(ctx, bob)))
}

// A claim taken again after a session was closed does not go with that end.
func TestClaimsOfEnded_TakenAgainAfterTheEnd(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t), zap.NewNop())
	ctx := tenant.Set(context.Background(), "alice")
	now := utc.Now()
	row := &model.Task{TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "open", Status: model.StatusInProgress}
	require.NoError(t, store.Create(ctx, row))
	take := func(at time.Time) {
		ok, err := store.SetClaim(ctx, row.ID, &model.Claim{ActorID: "mcp#codex-a1", ActorType: "agent", OwnerID: "alice", ClaimedAt: at, ExpiresAt: at.Add(time.Hour), Beats: []time.Time{at}}, at)
		require.NoError(t, err)
		require.True(t, ok)
	}
	end := &model.EndedHolder{SessionID: "codex-a1", At: now.Add(-time.Minute)}
	take(now)
	held, err := store.ClaimsOfEnded(ctx, end, now)
	require.NoError(t, err)
	assert.Empty(t, held)
}

// A person limited to some areas who deletes a project takes all of its tasks:
// a task has no area of its own.
func TestSoftDeleteByProject_UnderAnAreaLimit(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t), zap.NewNop())
	ctx, project := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	require.NoError(t, store.Create(ctx, &model.Task{TenantID: "alice", ProjectID: project, Key: "DEMO-1", Title: "open", Status: model.StatusTodo}))
	limited := areascope.With(ctx, &areascope.Scope{Areas: []string{"work"}, ProjectIDs: []bson.ObjectID{project}})
	require.NoError(t, store.SoftDeleteByProject(limited, project))
	left, err := store.FindAllByProjectID(ctx, project)
	require.NoError(t, err)
	assert.Empty(t, left)
}
