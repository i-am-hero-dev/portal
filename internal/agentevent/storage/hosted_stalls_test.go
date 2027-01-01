//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/service"
	stalls "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runs "iamhero.dev/internal/runner/service"
	store "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

func TestHostedStalls(t *testing.T) {
	ctx := proto.WithLeaseEpoch(context.Background(), 1)
	ses := dockermongo.SharedSession(t, "hosted_stalls")
	now := utc.Now()
	seen := now
	rn := &model.Runner{TenantID: "tenant", LastSeenAt: &seen}
	require.NoError(t, store.NewMongoStorage(ses).Create(ctx, rn))
	run := &model.Run{TenantID: rn.TenantID, OwnerID: "bob", RunnerID: &rn.ID, State: model.RunRunning, TaskID: bson.NewObjectID(), TaskKey: "T-1", LeaseEpoch: 1, LastBeatAt: &seen, KeeperSession: true}
	repo := store.NewRunStorage(ses)
	require.NoError(t, repo.Create(ctx, run))
	events := store.NewSessionStore(ses)
	require.NoError(t, events.EnsureIndexes(ctx))
	require.NoError(t, stalls.NewStallStorage(ses).EnsureIndexes(ctx))
	ingest := runs.SessionEvents{Runs: repo, Store: events}
	var seq int64
	send := func(kind agent.EventKind, id string) {
		seq++
		e := agent.Event{Seq: seq, Kind: kind}
		if id != "" {
			e.Approval = &agent.Approval{ID: id}
		}
		batch := proto.SessionBatch{LastSeq: seq, Events: []agent.Event{e}}
		for range 2 {
			_, checkErr := ingest.Ingest(ctx, rn, run.ID.Hex(), batch)
			require.NoError(t, checkErr)
		}
	}
	push := &pushes{devices: 1}
	check := func(label string, count int) {
		t.Helper()
		w, checkErr := service.NewWatchdog(service.WatchdogConfig{Hosted: store.NewSessionStore(ses).HostedStalls, Stalls: stalls.NewStallStorage(ses), Thresholds: fixedThresholds(t), Owners: oneOwner(t), Push: push.mock(t), Log: zap.NewNop(), Now: func() time.Time { return now }})
		require.NoError(t, checkErr)
		_, checkErr = w.Sweep(ctx)
		require.NoError(t, checkErr)
		r, checkErr := repo.Get(ctx, rn.TenantID, run.ID)
		require.NoError(t, checkErr)
		require.Equal(t, label, r.HostedLabel(!rn.Online(now)))
		require.Len(t, push.sent, count)
	}
	send(agent.EventAccepted, "")
	send(agent.EventApproval, "a")
	send(agent.EventApproval, "b")
	send(agent.EventApprovalDone, "a")
	send(agent.EventStalled, "")
	check("waiting for you", 0)
	send(agent.EventApprovalDone, "b")
	send(agent.EventStalled, "")
	check("stuck", 1)
	require.Equal(t, "bob", push.to, "the run's owner is told, not the tenant's")
	send(agent.EventOther, "")
	check("stuck", 1)
	send(agent.EventStalled, "")
	check("stuck", 1)
	n, err := ses.Collection("agent_stalls").CountDocuments(ctx, bson.M{"runID": run.ID, "notify": "sent"})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	send(agent.EventText, "")
	check("", 1)
	now = now.Add(2 * time.Minute)
	send(agent.EventStalled, "")
	check("runner offline", 1)
	seen = now
	_, err = ses.Collection("runners").UpdateOne(ctx, bson.M{"_id": rn.ID}, bson.M{"$set": bson.M{"lastSeenAt": now}})
	require.NoError(t, err)
	check("stuck", 2)
	send(agent.EventIntervention, "")
	check("needs you", 2)
	send(agent.EventAccepted, "")
	send(agent.EventStalled, "")
	push.devices = 0
	check("stuck", 2)
	before := push.calls
	push.devices = 1
	send(agent.EventApproval, "retry")
	now = now.Add(time.Minute)
	check("waiting for you", 2)
	require.Equal(t, before, push.calls)
	send(agent.EventApprovalDone, "retry")
	now = now.Add(time.Minute)
	seen = now
	_, err = ses.Collection("runners").UpdateOne(ctx, bson.M{"_id": rn.ID}, bson.M{"$set": bson.M{"lastSeenAt": now}})
	require.NoError(t, err)
	check("stuck", 3)
	check("stuck", 3)
	require.Equal(t, "A session is stuck", push.sent[2].Title)
	require.Equal(t, "/runner-sessions/"+run.ID.Hex(), push.sent[2].URL)
}
