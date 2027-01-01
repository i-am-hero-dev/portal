package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/utc"
)

// session is the live session of an orchestrator on the first machine.
func (o *orch) session() (*model.Run, *model.Runner) {
	rn := o.machines[0]
	r := o.orchestratorRun()
	r.RunnerID, r.State, r.LeaseEpoch, r.KeeperSession, r.SessionID = &rn.ID, model.RunRunning, 1, true, "claude"
	now := utc.Now()
	r.LastBeatAt, r.Orchestrator.Tick = &now, &model.Tick{ID: r.ID, At: now}
	o.store.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil)
	return r, rn
}

// Open cards hear once that the next run found no free place, and when the agent
// got its message. The words in between are no news, but for one after a silence.
func TestExchange_NoPlaceIsToldToTheCard(t *testing.T) {
	o := newOrch(t)
	r, rn := o.session()
	noted := true // the storage noted the word "no place"
	store := svcmocks.NewRunCommands(t)
	store.EXPECT().Commands(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, q *proto.CommandRequest) (proto.CommandReply, error) {
			return proto.CommandReply{Full: q.Full && noted}, nil
		})
	told := 0
	commands := runnersvc.SessionCommands{Runs: o.store, Store: store, Place: func(*model.Run) { told++ }}
	full := func() {
		now := utc.Now()
		r.Orchestrator.Tick.FullAt = &now // as the storage keeps it
	}
	call := func(q proto.CommandRequest) {
		t.Helper()
		q.Session = r.SessionID
		_, err := commands.Exchange(proto.WithLeaseEpoch(o.ctx, 1), rn, r.ID.Hex(), &q)
		require.NoError(t, err)
	}
	call(proto.CommandRequest{Op: proto.CommandPending})
	assert.Zero(t, told, "a place may be free")
	noted = false
	call(proto.CommandRequest{Op: proto.CommandPending, Full: true})
	assert.Zero(t, told, "a word that is not noted is not told")
	noted = true
	call(proto.CommandRequest{Op: proto.CommandPending, Full: true})
	assert.Equal(t, 1, told)
	full()
	call(proto.CommandRequest{Op: proto.CommandPending, Full: true})
	assert.Equal(t, 1, told, "a repeat says nothing new")

	// The computer was silent for three minutes: the cards said that it runs.
	silent := utc.Now().Add(-3 * time.Minute)
	r.Orchestrator.Tick.FullAt = &silent
	call(proto.CommandRequest{Op: proto.CommandPending, Full: true})
	assert.Equal(t, 2, told, "it waits again")
	full()
	call(proto.CommandRequest{Op: proto.CommandReceipt, ID: r.ID.Hex(), Keeper: "k", State: proto.CommandDelivered})
	assert.Equal(t, 3, told, "it runs")
}

// Whose budget pays for a run is looked at when a turn has a price, not else.
func TestIngest_TellsOfAPrice(t *testing.T) {
	o := newOrch(t)
	r, rn := o.session()
	store := svcmocks.NewRunEvents(t)
	store.EXPECT().Publish(mock.Anything, r, mock.Anything, mock.Anything).Return(proto.SessionAck{}, nil)
	var priced []bson.ObjectID
	in := runnersvc.SessionEvents{Runs: o.store, Store: store, Priced: func(_ context.Context, run *model.Run) { priced = append(priced, run.ID) }}
	for i, e := range []agent.Event{{Seq: 1, Kind: agent.EventStarted}, {Seq: 2, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{CostUSD: 2.5}}} {
		_, err := in.Ingest(proto.WithLeaseEpoch(o.ctx, 1), rn, r.ID.Hex(), proto.SessionBatch{Events: []agent.Event{e}, LastSeq: e.Seq})
		require.NoError(t, err)
		assert.Len(t, priced, i, "only a price is told")
	}
	assert.Equal(t, []bson.ObjectID{r.ID}, priced)
}
