package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// answersMock is a task storage that also keeps answers (the Mongo one does).
type answersMock struct {
	mockStorage
	set    bool
	judged []string // what went to the history, "all" for every verdict
	// between runs once after the comments were read, before the write.
	between func()
	fails   error // what a write returns
	lost    bool  // the write that fails is stored all the same
	rev     int
	answers []model.ScenarioResult
	report  *model.AnswersReport
	by      string
}

func (m *answersMock) ReplaceLastAnswers(_ context.Context, _ bson.ObjectID, rev int, step *model.AnswersStep) error {
	if f := m.between; f != nil {
		m.between = nil
		f()
	}
	if rev != m.rev {
		return task.ErrAnswersChanged
	}
	if m.fails != nil && !m.lost {
		return m.fails
	}
	m.set, m.answers, m.by, m.report = true, step.Answers, step.By, &step.Report
	m.judged = append(m.judged, step.Archive...)
	if step.ArchiveAll {
		m.judged = append(m.judged, "all")
	}
	m.rev++
	return m.fails
}

func (m *answersMock) NameAnswersReport(_ context.Context, _ bson.ObjectID, rev int, of model.AnswersReport) error {
	if rev != m.rev {
		return task.ErrAnswersChanged
	}
	if m.fails != nil && !m.lost {
		return m.fails
	}
	m.report = &of
	m.rev++
	return m.fails
}

// inOrder gives the comments times, one minute apart.
func inOrder(all ...*model.Comment) []*model.Comment {
	for i, c := range all {
		c.CreatedAt = time.Date(2026, 1, 2, 3, i, 0, 0, time.UTC)
	}
	return all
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
	ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		return &model.Task{ID: taskOID, AnswersRev: ts.rev, LastAnswers: ts.answers, AnswersReport: ts.report}, nil
	}
	svc, _ := newCommentTestService(t, cs, ts)
	ctx := commentTestCtx()

	require.NoError(t, svc.Delete(ctx, interim.ID.Hex()))
	require.False(t, ts.set, "a report without answers is not the one shown on the task")

	ts.answers, ts.report = latest.Report.Scenarios, &model.AnswersReport{ID: latest.ID, At: latest.CreatedAt}
	require.NoError(t, svc.Delete(ctx, latest.ID.Hex()))
	require.True(t, ts.set)
	require.Equal(t, old.Report.Scenarios, ts.answers)
	require.Equal(t, "bot-1", ts.by)
	require.Equal(t, []string{"S1"}, ts.judged, "the verdict was about the answer that is gone")

	ts.set = false
	require.NoError(t, svc.Delete(ctx, old.ID.Hex()))
	require.True(t, ts.set)
	require.Empty(t, ts.answers, "no report answers scenarios any more: cleared")
}

// The answers of an ok outlive the deletion of the report before it, and go with the ok.
func TestCommentService_Delete_KeepsAndTakesTheAnswersOfAReview(t *testing.T) {
	taskOID, sha := bson.NewObjectID(), "a1b2c3d400112233445566778899aabbccddeeff"
	report := func(result string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReport,
			Report: &model.Report{Scenarios: []model.ScenarioResult{{ID: "S1", Result: result}}}}
	}
	older, newer := report("partial"), report("not_run")
	pass := model.ScenarioResult{ID: "S1", Result: "pass", By: "bot"}
	ok := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReview,
		Review: &model.Review{Verdict: model.ReviewOK, SHA: sha, Answers: []model.ScenarioResult{pass}}}
	left := inOrder(older, newer, ok)
	cs := &mockCommentStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Comment, error) {
			for _, c := range left {
				if c.ID == id {
					return c, nil
				}
			}
			return nil, nil
		},
		findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return left, nil },
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			var rest []*model.Comment
			for _, c := range left {
				if c.ID != id {
					rest = append(rest, c)
				}
			}
			left = rest
			return nil
		},
	}
	ts := &answersMock{}
	ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		return &model.Task{ID: taskOID, AnswersRev: ts.rev, LastAnswers: ts.answers, AnswersReport: ts.report}, nil
	}
	svc, _ := newCommentTestService(t, cs, ts)

	ts.answers, ts.report = []model.ScenarioResult{pass}, &model.AnswersReport{ID: newer.ID, At: newer.CreatedAt}
	require.NoError(t, svc.Delete(commentTestCtx(), newer.ID.Hex()))
	require.Equal(t, []model.ScenarioResult{pass}, ts.answers)
	require.Empty(t, ts.judged, "what the owner said about the answer of the review stays")
	require.NoError(t, svc.Delete(commentTestCtx(), ok.ID.Hex()))
	require.Equal(t, older.Report.Scenarios, ts.answers)
	require.Empty(t, ts.judged, "the owner's verdicts outlive a review")
}

// A report that comes between the read and the write is read too, and wins.
func TestKeepReviewAnswers_AReportComesBetween(t *testing.T) {
	taskOID, x, y := bson.NewObjectID(), strings.Repeat("a", 40), strings.Repeat("b", 40)
	report := func(sha, result string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReport,
			Report: &model.Report{Commits: []model.CommitRef{{SHA: sha}}, Scenarios: []model.ScenarioResult{{ID: "S1", Result: result}}}}
	}
	ok := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReview,
		Review: &model.Review{Verdict: model.ReviewOK, SHA: x, Answers: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}}
	for name, busy := range map[string]bool{"once": false, "every time": true} {
		t.Run(name, func(t *testing.T) {
			failed := report(y, "fail")
			list := inOrder(report(x, "not_run"), ok, failed)[:2]
			ts := &answersMock{}
			ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
				return &model.Task{ID: taskOID, AnswersRev: ts.rev, LastAnswers: ts.answers, AnswersReport: ts.report}, nil
			}
			var comes func()
			comes = func() {
				if busy { // the answers are written again and again, and the ok still counts
					ts.rev++
					ts.between = comes
					return
				}
				list = append(list, failed)
				ts.answers = failed.Report.Scenarios
				ts.rev++
			}
			ts.between = comes
			svc, _ := newCommentTestService(t, &mockCommentStorage{
				findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return list, nil },
				findByIDFn:   func(context.Context, bson.ObjectID) (*model.Comment, error) { return ok, nil },
			}, ts)
			kept, err := svc.KeepReviewAnswers(commentTestCtx(), taskOID, ok.ID, x)
			require.False(t, kept)
			if busy {
				require.ErrorIs(t, err, task.ErrAnswersChanged)
				require.False(t, ts.set)
				return
			}
			require.NoError(t, err)
			require.Equal(t, failed.Report.Scenarios, ts.answers)
		})
	}
}

// The answers of an ok that is stored without its commit are not kept, and the reviewer hears why.
func TestKeepReviewAnswers_WithoutItsCommit(t *testing.T) {
	taskOID := bson.NewObjectID()
	ok := &model.Comment{ID: bson.NewObjectID(), TaskID: taskOID, Type: model.CommentReview,
		Review: &model.Review{Verdict: model.ReviewOK, Answers: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}}
	ts := &answersMock{}
	ts.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) { return &model.Task{ID: taskOID}, nil }
	svc, _ := newCommentTestService(t, &mockCommentStorage{
		findByTaskFn: func(context.Context, bson.ObjectID) ([]*model.Comment, error) { return []*model.Comment{ok}, nil },
		findByIDFn:   func(context.Context, bson.ObjectID) (*model.Comment, error) { return ok, nil },
	}, ts)
	kept, err := svc.KeepReviewAnswers(commentTestCtx(), taskOID, ok.ID, strings.Repeat("a", 40))
	require.ErrorContains(t, err, "without its commit")
	require.False(t, kept)
	require.False(t, ts.set)
}
