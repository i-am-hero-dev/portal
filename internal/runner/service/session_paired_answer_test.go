package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/utc"
)

// A paired answer that was committed is acknowledged from what the list returns, also with a
// denial that the run as read has no line for: the run is read once.
func TestExchange_APairedAnswerReadsTheRunOnce(t *testing.T) {
	for _, decision := range []string{proto.Allow, proto.Deny} {
		rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
		now := utc.Now()
		run := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", RunnerID: &rn.ID, SessionID: "s1", LeaseEpoch: 1,
			State: model.RunRunning, KeeperSession: true, LastBeatAt: &now}
		handle := strings.Repeat("a", 64)
		runs, store := runnermocks.NewRunStorage(t), mocks.NewApprovalStore(t)
		runs.EXPECT().Get(mock.Anything, "alice", run.ID).Return(run, nil).Once()
		store.EXPECT().Answer(mock.Anything, run, mock.Anything).Return(true, nil).Once()
		list := []model.SessionApproval{{Handle: handle, Decision: decision}, {Handle: "other", Decision: proto.Deny, Via: model.RefusedUnanswered}}
		store.EXPECT().Exchange(mock.Anything, run, mock.Anything).Return(proto.ApprovalReply{Pending: list}, nil).Once()

		reply, err := service.SessionApprovals{Runs: runs, Store: store}.Exchange(proto.WithLeaseEpoch(t.Context(), 1), rn, run.ID.Hex(),
			&proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: "s1", Handle: handle, Decision: decision})
		require.NoError(t, err)
		require.Equal(t, model.UnansweredMessage, reply.Pending[1].Message)
	}
}

// The list cannot be read after the answer was stored: the answer is still acknowledged.
func TestExchange_APairedAnswerStandsWhenTheListFails(t *testing.T) {
	for _, decision := range []string{proto.Allow, proto.Deny} {
		rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
		now, handle := utc.Now(), strings.Repeat("a", 64)
		run := &model.Run{ID: bson.NewObjectID(), TenantID: "alice", RunnerID: &rn.ID, SessionID: "s1", LeaseEpoch: 1,
			State: model.RunRunning, KeeperSession: true, LastBeatAt: &now,
			Approvals: model.ApprovalSlot{Epoch: 1, Session: "s1", Pending: []model.SessionApproval{{Handle: handle}}}}
		runs, store := runnermocks.NewRunStorage(t), mocks.NewApprovalStore(t)
		runs.EXPECT().Get(mock.Anything, "alice", run.ID).Return(run, nil).Once()
		store.EXPECT().Answer(mock.Anything, run, mock.Anything).Return(true, nil).Once()
		store.EXPECT().Exchange(mock.Anything, run, mock.Anything).Return(proto.ApprovalReply{}, assert.AnError).Once()

		reply, err := service.SessionApprovals{Runs: runs, Store: store}.Exchange(proto.WithLeaseEpoch(t.Context(), 1), rn, run.ID.Hex(),
			&proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: "s1", Handle: handle, Decision: decision})
		require.NoError(t, err)
		require.Len(t, reply.Pending, 1)
		require.Equal(t, decision, reply.Pending[0].Decision)
	}
}
