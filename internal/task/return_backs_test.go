package task_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestReturnBacks(t *testing.T) {
	backAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	back := &model.Comment{ID: bson.NewObjectID(), CreatedAt: backAt, Review: &model.Review{Verdict: model.ReviewBack, SHA: "aaaaaaa1"}}
	inReview := func(actorType string, moved time.Time) *model.Task {
		return &model.Task{ID: bson.NewObjectID(), TenantID: "u1", Key: "DEMO-1", Status: model.StatusReview, StatusHistory: []model.StatusChange{
			{From: model.StatusInProgress, To: model.StatusReview, ActorType: actorType, ChangedAt: moved},
		}}
	}
	later := backAt.Add(time.Minute)
	for name, c := range map[string]struct {
		found, read *model.Task
		sent        bool
		heads       openAt
	}{
		"handed over again by an agent": {found: inReview("agent", later), sent: true},
		"moved there by the owner":      {found: inReview("user", later), heads: "aaaaaaa1", sent: true},
		"by the owner, after a merge":   {found: inReview("user", later)},
		"its push may be on the way":    {found: inReview("agent", utc.Now())},
		"the back left it in review":    {found: inReview("agent", backAt.Add(-time.Minute))},
		"moved since it was found":      {found: inReview("agent", later), read: &model.Task{Status: model.StatusInProgress}},
	} {
		if c.read == nil {
			c.read = c.found
		} else {
			c.read.ID = c.found.ID
		}
		tasks, comments := taskmocks.NewService(t), taskmocks.NewCommentService(t)
		tasks.EXPECT().GetByID(mock.Anything, c.found.ID.Hex()).Return(c.read, nil).Maybe()
		comments.EXPECT().ListByTask(mock.Anything, c.found.ID.Hex()).Return([]*model.Comment{back}, nil).Maybe()
		if c.sent {
			tasks.EXPECT().Update(mock.Anything, c.found.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
				return *in.Status == model.StatusInProgress && in.SentBackAt == "aaaaaaa1" && in.From == c.read
			})).Return(c.read, nil).Once()
		}
		r := &task.ReturnBacks{
			Returned: noTasks,
			InReview: func(context.Context) ([]*model.Task, error) { return []*model.Task{c.found}, nil },
			Tasks:    tasks,
			Gate: task.BackGate{Comments: comments, History: func(context.Context, string) ([]*model.DescriptionChange, error) {
				return nil, nil
			}},
		}
		if c.heads != "" {
			r.Gate.Heads = c.heads
		}
		require.NoError(t, r.Run(t.Context()), name)
		assert.True(t, tasks.AssertExpectations(t), name)
	}
}

// A fix or an ok stored between the read and the move takes the move back.
func TestReturnBacks_StoredWhileItWasSentBack(t *testing.T) {
	backAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	back := &model.Comment{ID: bson.NewObjectID(), CreatedAt: backAt, Review: &model.Review{Verdict: model.ReviewBack, SHA: "aaaaaaa1"}}
	fix := &model.Comment{CreatedAt: backAt.Add(2 * time.Minute), Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: "bbbbbbb2"}}}}
	ok := &model.Comment{CreatedAt: backAt.Add(2 * time.Minute), Review: &model.Review{Verdict: model.ReviewOK, SHA: "aaaaaaa1"}}
	for name, tc := range map[string]struct {
		later  *model.Comment
		unheld bool // a hold ended into todo before the way back
	}{"a fix handed over": {fix, false}, "an ok": {ok, false}, "a fix, then unheld": {fix, true}, "an ok, then unheld": {ok, true}} {
		later := tc.later
		moved := func(to, by string) *model.Task {
			return &model.Task{ID: bson.NilObjectID, TenantID: "u1", Status: to, StatusHistory: []model.StatusChange{
				{To: to, ActorType: "agent", ChangedBy: by, ChangedAt: backAt.Add(time.Minute), SentBackAt: "aaaaaaa1"},
			}}
		}
		was, is := moved(model.StatusReview, "tok"), moved(model.StatusInProgress, task.ReturnActorID)
		if tc.unheld {
			is.Status = model.StatusTodo
			is.StatusHistory = append(is.StatusHistory, model.StatusChange{From: model.StatusInProgress, To: model.StatusTodo, Reason: model.NobodyHoldsIt})
		}
		tasks, comments := taskmocks.NewService(t), taskmocks.NewCommentService(t)
		tasks.EXPECT().GetByID(mock.Anything, was.ID.Hex()).Return(was, nil).Once()
		tasks.EXPECT().GetByID(mock.Anything, was.ID.Hex()).Return(is, nil).Once()
		comments.EXPECT().ListByTask(mock.Anything, was.ID.Hex()).Return([]*model.Comment{back}, nil).Once()
		comments.EXPECT().ListByTask(mock.Anything, was.ID.Hex()).Return([]*model.Comment{back, later}, nil).Once()
		tasks.EXPECT().Update(mock.Anything, was.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
			return *in.Status == model.StatusInProgress
		})).Return(is, nil).Once()
		tasks.EXPECT().Update(mock.Anything, was.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
			return *in.Status == model.StatusReview && in.RestoresReview
		})).Return(was, nil).Once()
		r := &task.ReturnBacks{
			Returned: noTasks,
			InReview: func(context.Context) ([]*model.Task, error) { return []*model.Task{was}, nil },
			Tasks:    tasks,
			Gate: task.BackGate{Comments: comments, History: func(context.Context, string) ([]*model.DescriptionChange, error) {
				return nil, nil
			}},
		}
		require.NoError(t, r.Run(t.Context()), name)
		assert.True(t, tasks.AssertExpectations(t), name)
	}
}

func noTasks(context.Context) ([]*model.Task, error) { return nil, nil }
