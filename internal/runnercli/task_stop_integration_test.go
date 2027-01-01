//go:build night

package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runnercli/mocks"
	"iamhero.dev/pkg/utc"
)

func TestTaskStopInterruptsAndReleases(t *testing.T) {
	svc, rn, r := commandFixture(t)
	runs := svc.Runs.(*storage.RunStorage)
	ctx := proto.WithLeaseEpoch(t.Context(), r.LeaseEpoch)
	call := func(q *proto.CommandRequest) (proto.CommandReply, error) {
		q.Session = r.SessionID
		return svc.Exchange(ctx, rn, r.ID.Hex(), q)
	}
	must := func(q *proto.CommandRequest) proto.CommandReply {
		v, err := call(q)
		require.NoError(t, err)
		return v
	}
	must(&proto.CommandRequest{Op: proto.CommandOpen, Keeper: "original"})
	next := &proto.CommandRequest{Op: proto.CommandNext}
	require.True(t, must(next).Grant)
	goal := &proto.CommandRequest{Op: proto.CommandEnqueue, ID: "goal", Kind: "continue", Text: "another turn", Expires: utc.Now().Add(time.Minute)}
	must(goal)
	other, err := runs.StopHostedTask(ctx, "other", r.TaskID)
	require.NoError(t, err)
	require.Nil(t, other)
	for range 2 {
		stopped, e := runs.StopHostedTask(ctx, r.TenantID, r.TaskID)
		require.NoError(t, e)
		require.True(t, stopped.TaskStop)
	}
	goal.ID = "later"
	_, err = call(goal)
	require.Error(t, err)
	require.Equal(t, proto.CommandCancelled, must(&proto.CommandRequest{Op: proto.CommandStatus, ID: "goal"}).Command.State)
	interrupt := must(next)
	require.True(t, interrupt.Grant)
	require.Equal(t, proto.CommandInterrupt, interrupt.Command.Kind)
	require.Equal(t, "original", interrupt.Command.Keeper)
	require.False(t, must(next).Grant)
	calls, h := 0, mocks.NewCommandHost(t)
	h.EXPECT().InterruptCommand(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _, _ string, pin ...string) (agent.Outcome, error) {
			calls++
			return agent.Outcome{Keeper: pin[0], State: agent.Delivered}, nil
		}).Maybe()
	require.NoError(t, handleCommand(ctx, h, r.SessionID, interrupt, func(q *proto.CommandRequest) error { _, e := call(q); return e }))
	require.Equal(t, 1, calls)
	stored, err := runs.Get(ctx, r.TenantID, r.ID)
	require.NoError(t, err)
	require.True(t, stored.CancelRequested)
	_, err = call(next)
	require.Error(t, err)
	for _, state := range []string{model.RunExited, model.RunCleaned} {
		stored, err = runs.UpdateByRunner(ctx, r.TenantID, r.ID, rn.ID, bson.D{{Key: "state", Value: state}})
		require.NoError(t, err)
	}
	require.False(t, stored.Live)
	_, err = runs.UpdateByRunner(ctx, r.TenantID, r.ID, rn.ID, bson.D{{Key: "state", Value: model.RunRunning}})
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}
