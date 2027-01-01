package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	runnersvcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

var errCoreMark = errors.New("the database is away")

// Another event starts a run, and it finishes, after the end of a review is known and
// before it is stored: that run did not see it, the next one is told, once.
func TestWake_AReviewWhoseEndIsWrittenSlowly(t *testing.T) {
	for name, markFails := range map[string]bool{"the comment is slow": false, "the first mark is lost": true} {
		t.Run(name, func(t *testing.T) {
			s := newWakes(t)
			hold := &taskmodel.ReviewHold{ID: bson.NewObjectID(), SHA: "a1b2c3d4"}
			k := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: s.project, Key: "DEMO-2", Status: taskmodel.StatusReview, ReviewHold: hold}
			run := &runnermodel.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: k.ID, TaskKey: k.Key, State: runnermodel.RunFailed, Reason: "its computer went away",
				CommitReview: &runnermodel.CommitReview{ReviewID: hold.ID, SHA: hold.SHA}}
			another := func() {
				before := len(s.texts)
				assert.NotContains(t, coreTold(s, coreReview("DEMO-3")), "lost its review")
				require.Len(t, s.texts, before+1)
				s.end(true)
			}
			runs, tasks, reviews := runnermocks.NewRunStorage(t), taskmocks.NewReadingStorage(t), taskmocks.NewHandoffs(t)
			runs.EXPECT().Get(mock.Anything, "alice", run.ID).Return(run, nil)
			tasks.EXPECT().FindByID(mock.Anything, k.ID).Return(k, nil)
			reviews.EXPECT().EndReview(mock.Anything, k.ID.Hex(), hold.ID.Hex()).Return(nil).Once()
			mark := func(_ context.Context, _ string, _ bson.ObjectID, at time.Time) (bool, error) {
				// The orchestrator reads the event by the time of the mark.
				s.happen(model.Event{Kind: model.EventNoVerdict, TaskKey: k.Key, Detail: run.Reason, SHA: hold.SHA, At: at})
				return true, nil
			}
			if markFails {
				runs.EXPECT().MarkNoVerdict(mock.Anything, "alice", run.ID, mock.Anything).Return(false, errCoreMark).Once()
			}
			runs.EXPECT().MarkNoVerdict(mock.Anything, "alice", run.ID, mock.Anything).RunAndReturn(mark).Once()
			trail := runnersvcmocks.NewEndTrail(t)
			trail.EXPECT().EndTrail(mock.Anything, mock.Anything).Return(nil, nil)
			runs.EXPECT().KeepCause(mock.Anything, "alice", run.ID, run.Reason).Return(run.Reason, nil)
			written := taskmocks.NewCommentStorage(t)
			written.EXPECT().FindByTaskID(mock.Anything, k.ID).Return(nil, nil)
			runs.EXPECT().EndedReviews(mock.Anything, k.ID, hold.SHA, mock.Anything).Return([]*runnermodel.Run{run}, nil)
			ends := &runnersvc.CommitReviewEnds{Written: written, Trail: trail, Runs: runs, Tasks: tasks, Reviews: reviews, Now: s.now, Comment: func(context.Context, bson.ObjectID, bson.ObjectID, string) error {
				if !markFails {
					another()
				}
				return nil
			}}
			if markFails {
				require.ErrorIs(t, ends.RunEnded(s.ctx, "alice", run.ID), errCoreMark)
				another()
			}
			require.NoError(t, ends.RunEnded(s.ctx, "alice", run.ID))

			before := len(s.texts)
			s.next()
			require.Len(t, s.texts, before+1)
			assert.Contains(t, s.woke(), "DEMO-2 lost its review, which ended without a verdict")
			s.end(true)
			s.skip += time.Minute
			s.next()
			assert.Len(t, s.texts, before+1, "told once")
			s.readsAfterTheTold()
		})
	}
}
