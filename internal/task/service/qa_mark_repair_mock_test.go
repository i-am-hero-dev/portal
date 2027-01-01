package service_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// A notice that never answers does not keep the second look at the parent from running.
func TestMarkQARound_AStalledNoticeDoesNotStopTheRepair(t *testing.T) {
	r := newMarkRig(t)
	parent := &model.Task{ID: bson.NewObjectID(), Status: model.StatusInProgress}
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusDone, ParentTaskID: &parent.ID}
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).Return(epic, nil)
	looked := make(chan struct{}, 8)
	r.store.EXPECT().FindByID(mock.Anything, parent.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) {
		looked <- struct{}{}
		copied := *parent
		return &copied, nil
	})
	r.store.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()
	release := r.stalledNotice()
	defer close(release)

	_, err := r.svc.MarkQARound(waits(t, 5*time.Second), epic.ID, bson.NewObjectID(), yes)

	require.NoError(t, err)
	assert.True(t, <-r.limited, "the notice is on its way and stalls")
	for range 3 { // whether it is done, its repair, and the second look
		select {
		case <-looked:
		case <-time.After(5 * time.Second):
			t.Fatal("the parent was not looked at again")
		}
	}
}

// The grandparent stalls after the parent was reopened: the next mark goes up the chain again.
func TestMarkQARound_ARepeatFinishesTheChain(t *testing.T) {
	r := newMarkRig(t)
	top := &model.Task{ID: bson.NewObjectID(), Status: model.StatusDone}
	parent := &model.Task{ID: bson.NewObjectID(), Status: model.StatusDone, ParentTaskID: &top.ID}
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-3", Status: model.StatusDone, ParentTaskID: &parent.ID}
	read := func(of *model.Task) func(context.Context, bson.ObjectID) (*model.Task, error) {
		return func(context.Context, bson.ObjectID) (*model.Task, error) { copied := *of; return &copied, nil }
	}
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).RunAndReturn(read(epic))
	r.store.EXPECT().FindByID(mock.Anything, parent.ID).RunAndReturn(read(parent))
	r.store.EXPECT().FindByID(mock.Anything, top.ID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Task, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}).Once()
	r.store.EXPECT().FindByID(mock.Anything, top.ID).RunAndReturn(read(top))
	written := map[bson.ObjectID]int{}
	r.store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, of *model.Task) error {
		written[of.ID]++
		for _, have := range []*model.Task{epic, parent, top} {
			if have.ID == of.ID {
				have.Status = of.Status
			}
		}
		return nil
	})
	r.quiet()
	round := bson.NewObjectID()

	_, err := r.svc.MarkQARound(waits(t, 50*time.Millisecond), epic.ID, round, yes)
	require.Error(t, err)
	assert.Equal(t, model.StatusDone, top.Status)

	_, err = r.svc.MarkQARound(tenant.Set(t.Context(), "acme"), epic.ID, round, yes)

	require.NoError(t, err)
	assert.Equal(t, model.StatusInProgress, top.Status)
	assert.Equal(t, 1, written[epic.ID])
}

// The epic moved on and is not marked after its parent was reopened: the parent completes
// again beside the answer, and a read that stalls there holds nobody.
func TestMarkQARound_CompletingAgainRunsBeside(t *testing.T) {
	r := newMarkRig(t)
	parent := bson.NewObjectID()
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusDone, ParentTaskID: &parent}
	release, limited := make(chan struct{}), make(chan bool, 1)
	defer close(release)
	copied := func(context.Context, bson.ObjectID) (*model.Task, error) { of := *epic; return &of, nil }
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).RunAndReturn(copied).Twice()
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Task, error) {
		_, has := ctx.Deadline()
		limited <- has
		<-release
		return nil, context.Canceled
	}).Once()
	r.store.EXPECT().FindByID(mock.Anything, parent).Return(&model.Task{ID: parent, Status: model.StatusDone}, nil).Once()
	r.store.EXPECT().FindByID(mock.Anything, parent).Return(&model.Task{ID: parent, Status: model.StatusInProgress}, nil)
	r.store.EXPECT().Update(mock.Anything, mock.Anything).Return(task.ErrTaskChanged).Once()
	judged := 0
	once := func(context.Context, *model.Task) (bool, error) { judged++; return judged == 1, nil }

	_, err := r.svc.MarkQARound(waits(t, 5*time.Second), epic.ID, bson.NewObjectID(), once)

	require.NoError(t, err)
	assert.True(t, <-limited, "on a limit of its own")
}

// Completing the parent again after a refused mark stores it done: what follows that write,
// the confirmation and the live updates among it, keeps a limit.
func TestMarkQARound_WhatFollowsACompletionKeepsALimit(t *testing.T) {
	r := newMarkRig(t)
	parent := &model.Task{ID: bson.NewObjectID(), Status: model.StatusDone}
	epic := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusDone, ParentTaskID: &parent.ID}
	read := func(of *model.Task) func(context.Context, bson.ObjectID) (*model.Task, error) {
		return func(context.Context, bson.ObjectID) (*model.Task, error) { copied := *of; return &copied, nil }
	}
	r.store.EXPECT().FindByID(mock.Anything, epic.ID).RunAndReturn(read(epic))
	r.store.EXPECT().FindByID(mock.Anything, parent.ID).RunAndReturn(read(parent))
	r.store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, of *model.Task) error {
		if of.ID == epic.ID {
			return task.ErrTaskChanged
		}
		parent.Status = of.Status
		return nil
	})
	limited := make(chan bool, 4)
	var counted atomic.Int32
	count := func(ctx context.Context, _ bson.ObjectID, _ string) (int64, error) {
		if counted.Add(1) == 2 { // the confirmation, after the parent is stored done
			_, has := ctx.Deadline()
			limited <- has
		}
		return 0, nil
	}
	r.store.EXPECT().CountByParentAndStatus(mock.Anything, parent.ID, model.StatusDone).RunAndReturn(count)
	r.store.EXPECT().CountSubtasks(mock.Anything, mock.Anything).Return(map[string]model.SubtaskCount{parent.ID.Hex(): {Done: 1}}, nil)
	r.quiet()
	judged := 0
	once := func(context.Context, *model.Task) (bool, error) { judged++; return judged == 1, nil }

	_, err := r.svc.MarkQARound(waits(t, 5*time.Second), epic.ID, bson.NewObjectID(), once)

	require.NoError(t, err)
	select {
	case has := <-limited:
		assert.True(t, has)
	case <-time.After(5 * time.Second):
		t.Fatal("the completed parent was not confirmed")
	}
}
