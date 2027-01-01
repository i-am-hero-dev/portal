//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/service/mocks"
)

// The log is full with A's timeout as its oldest line, and B is denied after the sync read the
// run and before its exchange: A's line is gone and only A is told that nobody answered.
func TestApprovals_ADenialDuringASyncKeepsTheTimeoutMessage(t *testing.T) {
	a := newApprovalList(t)
	asks := []proto.SessionApproval{{Handle: "a", Request: "1", Tool: "Bash"}, {Handle: "b", Request: "2", Tool: "Bash"}}
	for i := range asks {
		asks[i].Handle = model.RequestHash(asks[i].Handle)
	}
	a.sync(asks...)
	decide := func(write func(context.Context, *model.Run, *model.ApprovalRecord) (bool, error), rec *model.ApprovalRecord) {
		won, err := write(a.ctx, a.run, rec)
		require.NoError(t, err)
		require.True(t, won)
	}
	timeout := record(asks[0].Handle, model.Deny)
	timeout.Via = model.RefusedUnanswered
	decide(a.sessions.Answer, timeout)
	for i := range model.MaxApprovalLog - 1 {
		decide(a.sessions.Settle, record(fmt.Sprintf("h-%d", i), model.Allow))
	}
	require.Equal(t, asks[0].Handle, a.stored().ApprovalLog[0].Handle, "A is the oldest of a full log")

	store := mocks.NewApprovalStore(t)
	denied := false
	store.EXPECT().Exchange(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, r *model.Run, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
			if !denied {
				denied = true
				decide(a.sessions.Answer, record(asks[1].Handle, model.Deny))
				require.Nil(t, a.stored().SettledApproval(asks[0].Handle), "B's line pushed A's out")
			}
			return a.sessions.Exchange(ctx, r, q)
		}).Twice()
	hub := service.SessionApprovals{Runs: a.runs, Store: store}
	rn := &model.Runner{ID: *a.run.RunnerID, TenantID: a.run.TenantID}
	for range 2 { // the reply, and the runner asking again
		reply, err := hub.Exchange(a.ctx, rn, a.run.ID.Hex(), &proto.ApprovalExchange{Op: proto.ApprovalSync, Session: movedSession, Pending: asks})
		require.NoError(t, err)
		require.Equal(t, []string{model.UnansweredMessage, ""}, []string{reply.Pending[0].Message, reply.Pending[1].Message})
	}
}
