package task

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// sentBack is a task that an ok can put back in review.
type sentBack struct {
	task     *model.Task
	comments []*model.Comment
	stands   bool
	err      error
	saved    *UpdateInput
}

func (s *sentBack) GetByID(context.Context, string) (*model.Task, error) { return s.task, nil }
func (s *sentBack) Update(_ context.Context, _ string, in *UpdateInput) (*model.Task, error) {
	s.saved = in
	return s.task, nil
}
func (s *sentBack) ListByTask(context.Context, string) ([]*model.Comment, error) {
	return s.comments, nil
}
func (s *sentBack) BackStands(context.Context, bson.ObjectID) (bool, error) { return s.stands, s.err }

func TestReviewRestorer(t *testing.T) {
	at, sha := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC), strings.Repeat("a", 40)
	verdict := func(minute int, v string) *model.Comment {
		return &model.Comment{AuthorID: "t#codex-1", CreatedAt: at.Add(time.Duration(minute) * time.Minute), Review: &model.Review{Verdict: v, SHA: sha}}
	}
	for name, tc := range map[string]struct {
		change func(s *sentBack)
		moved  bool
		fails  bool
	}{
		"an ok replaced the back": {func(*sentBack) {}, true, false},
		"the task went to todo as nobody held it": {func(s *sentBack) {
			s.task.Status = model.StatusTodo
			s.task.StatusHistory = append(s.task.StatusHistory, model.StatusChange{
				From: model.StatusInProgress, To: model.StatusTodo, Reason: model.NobodyHoldsIt, ChangedAt: at.Add(4 * time.Minute),
			})
		}, true, false},
		"somebody put it to todo": {func(s *sentBack) {
			s.task.Status = model.StatusTodo
			s.task.StatusHistory = append(s.task.StatusHistory, model.StatusChange{From: model.StatusInProgress, To: model.StatusTodo})
		}, false, false},
		"a back of another review stands":  {func(s *sentBack) { s.stands = true }, false, false},
		"the other reviews cannot be read": {func(s *sentBack) { s.err = errors.New("mongo down") }, false, true},
		"no ok":                            {func(s *sentBack) { s.comments = s.comments[:1] }, false, false},
	} {
		s := &sentBack{
			task:     &model.Task{ID: bson.NewObjectID(), Status: model.StatusInProgress, StatusHistory: []model.StatusChange{{From: model.StatusReview, To: model.StatusInProgress, ChangedBy: "codex", ChangedAt: at.Add(2 * time.Minute), SentBackAt: sha}}},
			comments: []*model.Comment{verdict(1, model.ReviewBack), verdict(3, model.ReviewOK)},
		}
		tc.change(s)
		moved, err := (&ReviewRestorer{Tasks: s, Comments: s, Backs: s}).Restore(t.Context(), s.task.ID)
		require.Equal(t, tc.fails, err != nil, name)
		assert.Equal(t, tc.moved, moved, name)
		assert.Equal(t, tc.moved, s.saved != nil && s.saved.RestoresReview, name)
	}
}
