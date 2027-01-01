package service

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// answersStorage is the task storage of a test with the write of the derived answers.
type answersStorage struct {
	*mocks.Storage
	*servicemocks.DerivedAnswersStore
}

// What a back or newer work took away from the answers of an ok comes back once the
// comment that took it is deleted, unless another one takes it away; a back that gets the
// commit of the ok withdraws them.
func TestAnswers_FollowTheBacksAndNewerWork(t *testing.T) {
	x, y, taskID := strings.Repeat("a", 40), strings.Repeat("b", 40), bson.NewObjectID()
	comment := func(minute int, c *model.Comment) *model.Comment {
		c.ID, c.TaskID, c.CreatedAt = bson.NewObjectID(), taskID, time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC)
		return c
	}
	report := func(minute int, sha string) *model.Comment {
		return comment(minute, &model.Comment{Type: model.CommentReport, Report: &model.Report{Commits: []model.CommitRef{{SHA: sha}}}})
	}
	review := func(minute int, r model.Review) *model.Comment {
		return comment(minute, &model.Comment{Type: model.CommentReview, Review: &r})
	}
	handed := report(1, x)
	ok := review(2, model.Review{Verdict: model.ReviewOK, SHA: x, Answers: []model.ScenarioResult{{ID: "S1", Result: "pass"}}})
	back := review(3, model.Review{Verdict: model.ReviewBack, SHA: x})
	second := review(4, model.Review{Verdict: model.ReviewBack, SHA: x})
	late := review(3, model.Review{Verdict: model.ReviewBack, Late: true, TakesBack: x})
	newer := report(3, y)
	for name, tc := range map[string]struct {
		comments []*model.Comment
		deleted  *model.Comment // nil: the commit is written on the back
		want     int            // the answers the task keeps
	}{
		"one of two backs":             {[]*model.Comment{handed, ok, back, second}, back, 0},
		"the only back":                {[]*model.Comment{handed, ok, back}, back, 1},
		"a late one that takes it":     {[]*model.Comment{handed, ok, late}, late, 1},
		"a report of newer work":       {[]*model.Comment{handed, ok, newer}, newer, 1},
		"a back gets the commit later": {[]*model.Comment{handed, ok, back}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			list := slices.Clone(tc.comments)
			slices.SortStableFunc(list, func(a, b *model.Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
			comments, pub := mocks.NewCommentStorage(t), eventmocks.NewPublisher(t)
			tasks := &answersStorage{mocks.NewStorage(t), servicemocks.NewDerivedAnswersStore(t)}
			tasks.Storage.EXPECT().FindByID(mock.Anything, taskID).Return(&model.Task{ID: taskID, LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}, nil)
			comments.EXPECT().FindByTaskID(mock.Anything, taskID).RunAndReturn(func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return list, nil })
			pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
			var kept []model.ScenarioResult
			tasks.DerivedAnswersStore.EXPECT().ReplaceLastAnswers(mock.Anything, taskID, 0, mock.Anything).
				RunAndReturn(func(_ context.Context, _ bson.ObjectID, _ int, step *model.AnswersStep) error {
					kept = step.Answers
					return nil
				}).Once()
			svc, err := NewCommentService(CommentConfig{Storage: comments, TaskStorage: tasks, Publisher: pub, Logger: zap.NewNop()})
			require.NoError(t, err)

			if tc.deleted == nil {
				comments.EXPECT().SetReviewSHA(mock.Anything, back.ID, x).Return(nil).Once()
				comments.EXPECT().FindByID(mock.Anything, back.ID).Return(back, nil)
				require.NoError(t, svc.SetReviewSHA(commentTestCtx(), back.ID, x))
			} else {
				comments.EXPECT().FindByID(mock.Anything, tc.deleted.ID).Return(tc.deleted, nil)
				comments.EXPECT().SoftDelete(mock.Anything, tc.deleted.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
					list = slices.DeleteFunc(list, func(c *model.Comment) bool { return c == tc.deleted })
					return nil
				}).Once()
				require.NoError(t, svc.Delete(commentTestCtx(), tc.deleted.ID.Hex()))
			}
			assert.Len(t, kept, tc.want)
		})
	}
}
