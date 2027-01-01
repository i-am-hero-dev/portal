package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/claimwaits"
	waitmocks "iamhero.dev/internal/orchestrator/claimwaits/mocks"
	"iamhero.dev/internal/orchestrator/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// offers states that of the listed sessions only free has nothing to do, for one look.
func (r *handRig) offers(listed []string, free string) {
	r.t.Helper()
	out, events := r.svc.cfg.HandOuts.(*mocks.HandOuts), r.svc.cfg.Events.(*mocks.Events)
	a := mock.Anything
	out.EXPECT().Able(a, a, a).Unset()
	events.EXPECT().Free(a, a, a).Unset()
	events.EXPECT().FreeBut(a, a, a, a).Unset()
	out.EXPECT().Able(a, r.set.ProjectID, listed).Return(listed, nil)
	events.EXPECT().Free(a, listed, a).Return([]string{free}, nil)
	if len(listed) > 1 {
		out.EXPECT().Able(a, r.set.ProjectID, []string{free}).Return([]string{free}, nil)
	}
	events.EXPECT().FreeBut(a, []string{free}, a, a).Return([]string{free}, nil)
}

// releases sweeps the waiting claims once and returns the id of the task that was released.
func releases(t *testing.T, parked *taskmodel.Task, busyIn string) bson.ObjectID {
	t.Helper()
	store, tasks, holders := waitmocks.NewStore(t), waitmocks.NewTasks(t), mocks.NewHolders(t)
	var released bson.ObjectID
	store.EXPECT().ParkedClaims(mock.Anything, mock.Anything, mock.Anything).Return([]*taskmodel.Task{parked}, nil).Once()
	holders.EXPECT().Holder(mock.Anything, parked.Claim.ActorID, mock.Anything).Return(&orchestrator.Holder{Sessions: []string{busyIn}, BusyIn: busyIn}, nil).Once()
	tasks.EXPECT().ReleaseWait(mock.Anything, parked, busyIn).RunAndReturn(func(_ context.Context, seen *taskmodel.Task, _ string) error {
		released = seen.ID
		return nil
	}).Once()
	store.EXPECT().UndoneWaitReleases(mock.Anything).Return(nil, nil).Once()
	run := &claimwaits.Releaser{Store: store, Holders: holders, Tasks: tasks, Log: zap.NewNop()}
	require.NoError(t, run.Run(t.Context()))
	return released
}

// A free session gets the released task at the look itself, without a run.
func TestWaits_AFreeSessionGetsTheReleasedTask(t *testing.T) {
	r := newHand(t, "s1", "s2")
	k := r.task("DEMO-21", taskmodel.PriorityHigh)
	k.Claim = &taskmodel.Claim{ActorID: "key1#1-2-3", OwnerID: "alice", ExpiresAt: r.now.Add(1)}
	r.offers([]string{"s1", "s2"}, "s2")
	r.look()
	require.Empty(t, r.given, "it is held")

	after := *k
	after.ID, after.Claim = releases(t, k, "s1"), nil
	r.work = []taskmodel.Task{after}
	r.look()
	require.Len(t, r.given, 1)
	assert.Equal(t, "s2", r.given[0].SessionID)
	assert.Equal(t, k.ID, r.given[0].Task.ID)
}
