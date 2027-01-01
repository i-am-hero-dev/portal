package mcpserver_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/runner"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
)

// Two starts with a reason at once: both see no review of the task, the conditional hold
// lets one through, and only that one queues a run.
func TestStartReview_TwoReasonedStartsAtOnceQueueOneRun(t *testing.T) {
	v := newRVRig(t)
	var mu sync.Mutex
	var held *taskmodel.ReviewHold
	var holds, runs atomic.Int32
	var arrived sync.WaitGroup
	arrived.Add(2)
	store := taskmocks.NewHandoffStorage(t)
	store.EXPECT().FindByID(mock.Anything, v.work.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		mu.Lock()
		defer mu.Unlock()
		found := *v.work
		found.ReviewHold = held
		return &found, nil
	})
	store.EXPECT().SetReviewHold(mock.Anything, v.work.ID, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, r *taskmodel.ReviewHold, _ *taskmodel.VerdictCommit, now time.Time) (bool, error) {
			arrived.Done()
			arrived.Wait()
			mu.Lock()
			defer mu.Unlock()
			if held.ActiveAt(now) {
				return false, nil
			}
			held = r
			holds.Add(1)
			return true, nil
		}).Twice()
	verdicts := taskmocks.NewReviewedComments(t)
	verdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).Return(nil, nil)
	v.cfg.Handoffs = tasksvc.NewHandoffService(store, verdicts, event.NewNoopPublisher(zap.NewNop()), nil, zap.NewNop())
	h := rvHosted(v, false)
	h.EXPECT().Ready(mock.Anything, mock.Anything, rvSHA).Return(nil)
	h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *runner.CommitReviewStart) error {
		runs.Add(1)
		return nil
	})
	args := rvStartArgs("Codex", "")
	args["again"], args["reason"] = true, "the cause is fixed"

	var refused atomic.Int32
	var done sync.WaitGroup
	for range 2 {
		done.Go(func() {
			if text, failed := v.call(t, "start_review", args); failed {
				assert.Contains(t, text, "reads")
				refused.Add(1)
			}
		})
	}
	done.Wait()
	assert.EqualValues(t, 1, holds.Load(), "one hold")
	assert.EqualValues(t, 1, runs.Load(), "one run")
	assert.EqualValues(t, 1, refused.Load())
}
