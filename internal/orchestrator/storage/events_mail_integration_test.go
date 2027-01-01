//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A message to the orchestrator is read by its project and time, not by the session that was
// live when it came: a new session reads it too.
func TestEvents_MessagesToTheOrchestrator(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := actor.WithOwner(tenant.Set(context.Background(), tid), "alice")
	mail, events := msgstore.New(ses), storage.NewEvents(ses)
	require.NoError(t, mail.EnsureIndexes(ctx))
	project, since := bson.NewObjectID(), utc.Now().Truncate(time.Millisecond).Add(-time.Hour)
	send := func(tenantID, kind string, of bson.ObjectID, at time.Time, text string) *agentmsg.Message {
		m := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: tenantID, ProjectID: of, Kind: kind, FromSession: "d1", Text: text, By: "agent", CreatedAt: at, ExpireAt: at.Add(48 * time.Hour)}
		require.NoError(t, mail.Insert(actor.WithOwner(tenant.Set(context.Background(), tenantID), "alice"), m))
		return m
	}
	first := send(tid, agentmsg.KindOrchestrator, project, since, "at the start")
	send(tid, agentmsg.KindOrchestrator, project, since.Add(-time.Millisecond), "before")
	send(tid, agentmsg.KindOrchestrator, project, since.Add(time.Minute), "at the end")
	send(tid, agentmsg.KindOrchestrator, bson.NewObjectID(), since, "another project")
	send("bob", agentmsg.KindOrchestrator, project, since, "another tenant")
	// Of the owner before: the settings are another person's now.
	old := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: tid, ProjectID: project, Kind: agentmsg.KindOrchestrator, Text: "of the one before", CreatedAt: since, ExpireAt: since.Add(48 * time.Hour)}
	require.NoError(t, mail.Insert(actor.WithOwner(ctx, "carol"), old))

	got, err := events.Between(ctx, &orchestrator.EventQuery{ProjectID: project, ProjectKey: "DEMO", Owner: "alice", Since: since, Until: since.Add(time.Minute)})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, model.Event{Kind: model.EventMessage, At: got[0].At, SessionID: "d1", Detail: first.ID.Hex(), Text: "at the start", By: "agent"}, got[0])
	assert.True(t, got[0].At.Equal(since))

	// It has no session and is still its sender's alone, also in a shared workspace.
	read, err := mail.FindMessage(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "alice", read.OwnerID)
	_, err = mail.FindMessage(actor.WithOwner(ctx, "carol"), first.ID)
	require.ErrorContains(t, err, "message not found")
}

// Which runs were given a message is read from the runs, and a message from before the time
// mark of the other events is still read.
func TestEvents_MessagesAndTheRunsThatGotThem(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	ctx := actor.WithOwner(tenant.Set(context.Background(), "tenant-"+bson.NewObjectID().Hex()), "alice")
	mail, events, store := msgstore.New(ses), storage.NewEvents(ses), storage.New(ses)
	require.NoError(t, mail.EnsureIndexes(ctx))
	require.NoError(t, store.EnsureIndexes(ctx))
	project, now := bson.NewObjectID(), utc.Now().Truncate(time.Millisecond)
	m := &agentmsg.Message{ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), ProjectID: project, Kind: agentmsg.KindOrchestrator, Text: "look", CreatedAt: now.Add(-time.Hour), ExpireAt: now.Add(time.Hour)}
	require.NoError(t, mail.Insert(ctx, m))

	got, err := events.Between(ctx, &orchestrator.EventQuery{ProjectID: project, ProjectKey: "DEMO", Owner: "alice", Since: now.Add(-time.Minute), Until: now, LettersSince: now.Add(-2 * time.Hour)})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, m.ID.Hex(), got[0].Detail)

	run := &model.Run{ProjectID: project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: now, Letters: []bson.ObjectID{m.ID}, Turn: model.Turn{Session: bson.NewObjectID()}}
	require.NoError(t, store.AddRun(ctx, run))
	require.NoError(t, store.AddRun(ctx, &model.Run{ProjectID: project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: now}))
	runs, err := store.Carriers(ctx, project, []bson.ObjectID{m.ID, bson.NewObjectID()})
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, []any{run.RunID, run.Letters, run.Session, false}, []any{runs[0].RunID, runs[0].Letters, runs[0].Session, runs[0].Done})
}

// A run that was cancelled before or during its turn did not exit well, so it read nothing.
func TestEvents_Finished(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), tid)
	well, queued, stopped := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err := ses.Collection("agent_runs").InsertMany(ctx, []bson.M{
		{"_id": well, "tenantID": tid, "state": runnermodel.RunCleaned, "exitCode": 0},
		{"_id": queued, "tenantID": tid, "state": runnermodel.RunCancelled},
		{"_id": stopped, "tenantID": tid, "state": runnermodel.RunCleaned, "cancelRequested": true, "exitCode": -1},
	})
	require.NoError(t, err)
	got, err := storage.NewEvents(ses).Finished(ctx, []bson.ObjectID{well, queued, stopped})
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{well}, got)
}

// Letters come in the order of their storing, also those of one millisecond: the send counts
// the runs of the backlog in the order that the runs take them.
func TestEvents_LettersComeInTheStoredOrder(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	ctx := actor.WithOwner(tenant.Set(context.Background(), "tenant-"+bson.NewObjectID().Hex()), "alice")
	mail, events := msgstore.New(ses), storage.NewEvents(ses)
	require.NoError(t, mail.EnsureIndexes(ctx))
	project, now := bson.NewObjectID(), utc.Now().Truncate(time.Millisecond)
	first, second, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for _, m := range []struct {
		id bson.ObjectID
		at time.Time
	}{{third, now}, {second, now.Add(-time.Second)}, {first, now.Add(-time.Second)}} {
		require.NoError(t, mail.Insert(ctx, &agentmsg.Message{ID: m.id, TenantID: tenant.MustGet(ctx), ProjectID: project,
			Kind: agentmsg.KindOrchestrator, Text: "look", CreatedAt: m.at, ExpireAt: m.at.Add(time.Hour)}))
	}

	got, err := events.Letters(ctx, &orchestrator.EventQuery{ProjectID: project, Owner: "alice", Since: now.Add(-time.Minute), Until: now.Add(time.Second)})

	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, []string{first.Hex(), second.Hex(), third.Hex()}, []string{got[0].Detail, got[1].Detail, got[2].Detail})
}
