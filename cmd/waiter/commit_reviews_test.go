package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// The end of a review without a verdict is told by several at once: one of them writes
// the comment, and that it is there is no error for the others. That the storage takes
// one comment for an id is TestCreate_OneIDAtTheSameMoment of the task storage.
func TestCommentOnce(t *testing.T) {
	id, taskID, broken := bson.NewObjectID(), bson.NewObjectID(), errors.New("no database")
	for name, c := range map[string]struct{ err, want error }{
		"the first one":  {},
		"it is there":    {err: task.ErrCommentExists},
		"another reason": {err: broken, want: broken},
	} {
		t.Run(name, func(t *testing.T) {
			var got []any
			write := commentOnce(func(_ context.Context, id bson.ObjectID, taskID, body, kind string) (*taskmodel.Comment, error) {
				got = []any{id, taskID, body, kind}
				return nil, c.err
			})
			require.ErrorIs(t, write(t.Context(), id, taskID, "no verdict"), c.want)
			require.Equal(t, []any{id, taskID.Hex(), "no verdict", taskmodel.CommentSystem}, got)
		})
	}
}

// Eight ends of one review without a verdict, told at the same moment, go through what
// the waiter puts together: every one writes under the id of the run and marks it, so the
// task has one comment and the run keeps the time of its first mark.
func TestCommitReviewEnds_ManyAtOnceLeaveOneComment(t *testing.T) {
	const callers = 8
	log, review, sha := zap.NewNop(), bson.NewObjectID(), "1a2b3c4d5e6f"
	reviewed := taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), Key: "DEMO-1",
		Status: taskmodel.StatusReview, ReviewHold: &taskmodel.ReviewHold{ID: review, SHA: sha}}
	run := runnermodel.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: reviewed.ID, State: runnermodel.RunFailed,
		Reason: "its computer went away", CommitReview: &runnermodel.CommitReview{ReviewID: review, SHA: sha}}

	var mu sync.Mutex // guards the records below
	var read, held = 0, true
	var sent []bson.ObjectID
	var stored []taskmodel.Comment
	var marks []time.Time
	var markedAt *time.Time
	var together, again sync.WaitGroup // all eight read, and read again, before any of them writes
	together.Add(callers)
	again.Add(callers)

	runs, comments := runnermocks.NewRunStorage(t), taskmocks.NewReviewedComments(t)
	tasks, holds := taskmocks.NewStorage(t), taskmocks.NewHandoffStorage(t)
	runs.EXPECT().Get(mock.Anything, "alice", run.ID).RunAndReturn(func(context.Context, string, bson.ObjectID) (*runnermodel.Run, error) {
		mu.Lock()
		out, c := run, *run.CommitReview
		c.NoVerdict, c.NoVerdictAt = markedAt != nil, markedAt
		out.CommitReview = &c
		mu.Unlock()
		return &out, nil
	})
	runs.EXPECT().EndedReviews(mock.Anything, reviewed.ID, sha, mock.Anything).Return([]*runnermodel.Run{&run}, nil)
	comments.EXPECT().FindByTaskID(mock.Anything, reviewed.ID).Return(nil, nil)
	trail := runnersvcmocks.NewEndTrail(t)
	trail.EXPECT().EndTrail(mock.Anything, mock.Anything).Return(nil, nil)
	runs.EXPECT().KeepCause(mock.Anything, "alice", run.ID, "its computer went away").Return("its computer went away", nil)
	runs.EXPECT().MarkNoVerdict(mock.Anything, "alice", run.ID, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, _ bson.ObjectID, at time.Time) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			marks = append(marks, at)
			if markedAt != nil {
				return false, nil
			}
			markedAt = &at
			return true, nil
		}).Times(callers)
	find := func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		mu.Lock()
		defer mu.Unlock()
		out := reviewed
		if !held {
			out.ReviewHold = nil
		}
		return &out, nil
	}
	asAlice := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })
	tasks.EXPECT().FindByID(asAlice, reviewed.ID).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		out, err := find(ctx, id)
		mu.Lock()
		read++
		n := read // each end reads twice before it writes; the comment service reads later
		mu.Unlock()
		for i, gate := range []*sync.WaitGroup{&together, &again} {
			if n > i*callers && n <= (i+1)*callers {
				gate.Done()
				gate.Wait()
			}
		}
		return out, err
	})
	holds.EXPECT().FindByID(mock.Anything, reviewed.ID).RunAndReturn(find)
	holds.EXPECT().ClearReviewHold(mock.Anything, reviewed.ID, review, (*taskmodel.VerdictCommit)(nil)).RunAndReturn(
		func(context.Context, bson.ObjectID, bson.ObjectID, *taskmodel.VerdictCommit) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			was := held
			held = false
			return was, nil
		})
	comments.EXPECT().Create(asAlice, mock.Anything).RunAndReturn(func(_ context.Context, c *taskmodel.Comment) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, c.ID)
		if slices.ContainsFunc(stored, func(have taskmodel.Comment) bool { return have.ID == c.ID }) {
			return task.ErrCommentExists
		}
		stored = append(stored, *c)
		return nil
	})
	pub := eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)

	ended, err := commitReviewEnds(runs, trail, tasks, holds, taskmocks.NewReadingStorage(t), comments, nil, pub, log)
	require.NoError(t, err)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			<-start
			assert.NoError(t, ended(context.Background(), "alice", run.ID))
		})
	}
	close(start)
	wg.Wait()

	assert.Equal(t, slices.Repeat([]bson.ObjectID{run.ID}, callers), sent)
	require.Len(t, stored, 1)
	assert.Equal(t, reviewed.ID, stored[0].TaskID)
	assert.Contains(t, stored[0].Body, "gave no verdict: its computer went away")
	require.NotNil(t, markedAt)
	assert.False(t, markedAt.IsZero(), "the orchestrator is told by this time")
	assert.Equal(t, marks[0], *markedAt)

	// One more end, after all of them, writes nothing. That the database keeps the first time and
	// refuses a second comment is tested in the storages of runs and tasks.
	require.NoError(t, ended(context.Background(), "alice", run.ID))
	assert.Len(t, sent, callers)
	assert.Len(t, marks, callers)
}
