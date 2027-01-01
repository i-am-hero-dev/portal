//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// orchestration is the stored live session of an orchestrator whose last turn ended.
type orchestration struct {
	t      *testing.T
	ctx    context.Context // of the tenant
	tenant string
	runs   *storage.RunStorage
	store  *storage.SessionStore
	id     bson.ObjectID
	seq    int64
}

func orchestratorRun(owner, state string) *model.Run {
	now := utc.Now()
	return &model.Run{
		ID: bson.NewObjectID(), TenantID: owner, OwnerID: "alice", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Mode: model.ModeAuto, Pipeline: model.SessionPipeline,
		Lane: model.OrchestratorLane, State: state, CreatedAt: now, UpdatedAt: now,
		Orchestration: model.Orchestration{Slot: "orchestrator-1", Orchestrator: &model.OrchestratorJob{ProjectID: bson.NewObjectID(), ProjectKey: "DEMO"}},
	}
}

func newOrchestration(t *testing.T) *orchestration {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	s := &orchestration{t: t, tenant: owner, ctx: tenant.Set(context.Background(), owner), runs: storage.NewRunStorage(ses), store: storage.NewSessionStore(ses)}
	require.NoError(t, s.runs.EnsureIndexes(s.ctx))
	require.NoError(t, s.store.EnsureIndexes(s.ctx))
	r := orchestratorRun(owner, model.RunRunning)
	now := utc.Now()
	r.LeaseEpoch, r.KeeperSession, r.SessionID, r.LastBeatAt = 1, true, "claude", &now
	runnerID := bson.NewObjectID()
	r.RunnerID = &runnerID
	r.Orchestrator.Tick = &model.Tick{ID: r.ID, At: now.Add(-time.Minute), TakenAt: &now, EndedAt: &now}
	require.NoError(t, s.runs.Create(s.ctx, r))
	s.id = r.ID
	s.call(&proto.CommandRequest{Op: proto.CommandOpen, Keeper: "k"})
	s.drain() // the first message of the run
	return s
}

func (s *orchestration) get() *model.Run {
	r, err := s.runs.Get(s.ctx, s.tenant, s.id)
	require.NoError(s.t, err)
	return r
}

func (s *orchestration) set(set bson.D) { require.NoError(s.t, s.runs.Set(s.ctx, s.tenant, s.id, set)) }

func (s *orchestration) call(q *proto.CommandRequest) proto.CommandReply {
	s.t.Helper()
	r := s.get()
	q.Session = r.SessionID
	reply, err := s.store.Commands(proto.WithLeaseEpoch(s.ctx, r.LeaseEpoch), r, q)
	require.NoError(s.t, err)
	return reply
}

// drain has the agent read what is queued.
func (s *orchestration) drain() {
	s.t.Helper()
	c := s.call(&proto.CommandRequest{Op: proto.CommandNext})
	if !c.Grant {
		return
	}
	for _, state := range []string{proto.CommandDelivered, proto.CommandExecuted} {
		s.call(&proto.CommandRequest{Op: proto.CommandReceipt, ID: c.Command.ID, Keeper: "k", State: state})
	}
}

// next queues the message of the next tick.
func (s *orchestration) next() {
	require.NoError(s.t, s.store.NextTick(s.ctx, s.tenant, s.id, &model.Tick{ID: bson.NewObjectID(), At: utc.Now()}, "DEMO-2 was handed over"))
}

// turnEnds: a turn into which the agent took this message is over. It reports
// whether that was the turn of the tick.
func (s *orchestration) turnEnds(answer, read string) bool {
	s.t.Helper()
	s.seq += 10
	s.set(bson.D{{Key: "sessionHigh", Value: s.seq}})
	return s.call(&proto.CommandRequest{Op: proto.CommandIdle, Seq: s.seq, Text: answer, Read: []string{proto.TextID(read)}}).Grant
}
