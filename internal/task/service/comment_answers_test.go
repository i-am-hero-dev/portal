package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// answersMock is a task storage that also keeps answers (the Mongo one does).
type answersMock struct {
	mockStorage
	set     bool
	answers []model.ScenarioResult
	by      string
}

func (m *answersMock) SetLastAnswers(_ context.Context, _ bson.ObjectID, a []model.ScenarioResult, by string) error {
	m.set, m.answers, m.by = true, a, by
	return nil
}

// Deleting the report whose answers sit on the task puts the previous
// report's answers back, or clears them (HERO-253).
func TestCommentService_Delete_RederivesLastAnswers(t *testing.T) {
	taskOID := bson.NewObjectID()
	old := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReport, AuthorType: "agent", AuthorName: "bot-1",
		Report: &model.Report{Scenarios: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}}
	latest := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReport,
		Report: &model.Report{Scenarios: []model.ScenarioResult{{ID: "S1", Result: "fail"}}}}
	interim := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReport, Report: &model.Report{}}
	deleted := map[bson.ObjectID]bool{}
	cs := &mockCommentStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Comment, error) {
			for _, c := range []*model.Comment{old, latest, interim} {
				if c.ID == id {
					return c, nil
				}
			}
			return nil, nil
		},
		findByTaskFn: func(_ context.Context, _ bson.ObjectID) ([]*model.Comment, error) {
			var out []*model.Comment
			for _, c := range []*model.Comment{old, latest, interim} {
				if !deleted[c.ID] {
					out = append(out, c)
				}
			}
			return out, nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error { deleted[id] = true; return nil },
	}
	ts := &answersMock{}
	svc, _ := newCommentTestService(t, cs, ts)
	ctx := commentTestCtx()

	require.NoError(t, svc.Delete(ctx, interim.ID.Hex()))
	require.False(t, ts.set, "a report without answers is not the one shown on the task")

	require.NoError(t, svc.Delete(ctx, latest.ID.Hex()))
	require.True(t, ts.set)
	require.Equal(t, old.Report.Scenarios, ts.answers)
	require.Equal(t, "bot-1", ts.by)

	ts.set = false
	require.NoError(t, svc.Delete(ctx, old.ID.Hex()))
	require.True(t, ts.set)
	require.Empty(t, ts.answers, "no report answers scenarios any more: cleared")
}
