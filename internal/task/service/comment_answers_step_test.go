package service

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// answersWorld is one task with its comments. The hooks run once, right after a report is
// stored and right after a comment is deleted, before the service goes on.
type answersWorld struct {
	list              []*model.Comment
	ts                *answersMock
	svc               *CommentServiceImpl
	created, softened func()
}

var worldSHA = strings.Repeat("a", 40)

func newAnswersWorld(t *testing.T) *answersWorld {
	w, taskOID := &answersWorld{ts: &answersMock{}}, bson.NewObjectID()
	w.ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		return &model.Task{ID: taskOID, AnswersRev: w.ts.rev, LastAnswers: slices.Clone(w.ts.answers), AnswersReport: w.ts.report}, nil
	}
	once := func(f *func()) {
		if g := *f; g != nil {
			*f = nil
			g()
		}
	}
	w.svc, _ = newCommentTestService(t, &mockCommentStorage{
		createFn: func(_ context.Context, c *model.Comment) error {
			w.add(c)
			once(&w.created)
			return nil
		},
		findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return slices.Clone(w.list), nil },
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Comment, error) {
			return w.list[slices.IndexFunc(w.list, func(c *model.Comment) bool { return c.ID == id })], nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			w.list = slices.DeleteFunc(slices.Clone(w.list), func(c *model.Comment) bool { return c.ID == id })
			once(&w.softened)
			return nil
		},
	}, w.ts)
	return w
}

func (w *answersWorld) add(c *model.Comment) {
	c.ID = bson.NewObjectID()
	w.list = inOrder(append(w.list, c)...)
}

func (w *answersWorld) report(t *testing.T, answers ...model.ScenarioResult) {
	_, err := w.svc.CreateReport(commentTestCtx(), bson.NewObjectID().Hex(), &model.Report{Summary: "s", Commits: []model.CommitRef{{SHA: worldSHA}}, Scenarios: answers})
	require.NoError(t, err)
}

// ok is a review whose answers are published at once.
func (w *answersWorld) ok(t *testing.T, id string) {
	c := &model.Comment{Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, SHA: worldSHA, Answers: []model.ScenarioResult{{ID: id, Result: "pass", By: "bot"}}}}
	w.add(c)
	kept, err := w.svc.KeepReviewAnswers(commentTestCtx(), c.TaskID, c.ID, worldSHA)
	require.NoError(t, err)
	require.True(t, kept)
}

// The report is stored, an ok puts it on the task, and the owner judges what they see
// there. The writer of the report comes last and leaves that verdict alone.
func TestAnswers_TheOwnerJudgesWhatAnOkPublished(t *testing.T) {
	w := newAnswersWorld(t)
	w.report(t, model.ScenarioResult{ID: "S1", Result: "fail"})
	w.ts.judged = nil
	w.created = func() {
		w.ok(t, "S1")
		require.Equal(t, []string{"all"}, w.ts.judged, "the first writer moves the verdicts on the report before")
		w.ts.judged = nil // from here on the owner judges the new answers
	}
	w.report(t, model.ScenarioResult{ID: "S1", Result: "not_run"})
	require.Empty(t, w.ts.judged)
	require.Equal(t, "pass", w.ts.answers[0].Result)
}

// The report is deleted, and an ok on another scenario writes before the deletion does.
func TestAnswers_AnOkFollowsADeletionFirst(t *testing.T) {
	w := newAnswersWorld(t)
	w.report(t, model.ScenarioResult{ID: "S1", Result: "pass"})
	w.ts.judged = nil
	w.softened = func() {
		w.ok(t, "S2")
		require.Equal(t, []string{"S1"}, w.ts.judged, "its answer is gone; the report did not answer S2")
	}
	require.NoError(t, w.svc.Delete(commentTestCtx(), w.list[0].ID.Hex()))
	require.Equal(t, []string{"S1"}, w.ts.judged, "once")
	require.Equal(t, []model.ScenarioResult{{ID: "S2", Result: "pass", By: "bot"}}, w.ts.answers)
}

// The writer of a report stopped before it wrote.
func TestAnswers_TheNextWriterDoesTheStep(t *testing.T) {
	w := newAnswersWorld(t)
	w.report(t, model.ScenarioResult{ID: "S1", Result: "fail"})
	w.ts.judged = nil
	w.add(&model.Comment{Type: model.CommentReport, Report: &model.Report{Commits: []model.CommitRef{{SHA: worldSHA}}, Scenarios: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}})
	w.ok(t, "S2")
	require.Equal(t, []string{"all"}, w.ts.judged)
	require.Len(t, w.ts.answers, 2)
}

// A task from before it kept the report of its answers gets the same answers again. The
// owner judges the old ones after the new report is stored, before or after its writer
// read the task: every verdict there is at the write goes.
func TestAnswers_AnOldTaskGetsTheSameAnswersAgain(t *testing.T) {
	w, fail := newAnswersWorld(t), model.ScenarioResult{ID: "S1", Result: "fail"}
	w.add(&model.Comment{Type: model.CommentReport, Report: &model.Report{Commits: []model.CommitRef{{SHA: worldSHA}}, Scenarios: []model.ScenarioResult{fail}}})
	w.ts.answers = []model.ScenarioResult{fail}
	w.created = func() {
		require.NotNil(t, w.ts.report, "named before the new report is there")
		require.Equal(t, w.list[0].ID, w.ts.report.ID)
	}
	w.report(t, fail)
	require.Equal(t, []string{"all"}, w.ts.judged)
	require.Equal(t, w.list[1].ID, w.ts.report.ID)
}
