package mcpserver_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// askOf calls a tool that must succeed and decodes its answer.
func askOf[T any](r *rig, tool string, args map[string]any) (out T) {
	r.t.Helper()
	require.NoError(r.t, json.Unmarshal([]byte(r.must(tool, args)), &out))
	return out
}

func verdictOf(key, summary string, at time.Time) *task.ProjectVerdict {
	v := &task.ProjectVerdict{}
	v.ID, v.CreatedAt = bson.NewObjectID(), at
	v.Review = &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: summary, Points: []taskmodel.ReviewPoint{
		{Likelihood: "now", Severity: "blocker", What: "it is lost"}, {Severity: "nit", What: "a word"}, {Severity: "nit", What: "a dot"},
	}}
	v.Task.Key, v.Task.Status = key, taskmodel.StatusInProgress
	return v
}

// What an orchestrator asks about reviews on every tick: the last day by default, a page at a
// time with a cursor that says where to go on, and the history of one task.
func TestMCP_ReviewLog(t *testing.T) {
	r := newRig(t)
	log := taskmocks.NewReviewLog(t)
	r.cfg.ReviewLog = log
	r.serve()
	old := utc.Now().Add(-72 * time.Hour).Truncate(time.Millisecond)
	first, second := verdictOf("WORK-1", "first look", old), verdictOf("WORK-1", "second look", old)
	since := func(from time.Time, limit int, before bson.ObjectID) any {
		return mock.MatchedBy(func(q task.VerdictQuery) bool {
			return q.ProjectID == r.project.ID && q.Since.Sub(from).Abs() < time.Minute && q.Limit == limit && q.BeforeID == before
		})
	}
	list := func(args map[string]any) *mcpserver.ListVerdictsOut {
		args["project_key"] = "WORK"
		out := askOf[mcpserver.ListVerdictsOut](r, "list_verdicts", args)
		return &out
	}

	log.EXPECT().ProjectVerdicts(mock.Anything, since(utc.Now().Add(-24*time.Hour), 0, bson.NilObjectID)).Return(nil, false, nil).Once()
	assert.Empty(t, list(map[string]any{}).Verdicts, "the last day by default")

	from := old.Add(-time.Hour).Truncate(time.Second)
	log.EXPECT().ProjectVerdicts(mock.Anything, since(from, 1, bson.NilObjectID)).Return([]*task.ProjectVerdict{second}, true, nil).Once()
	page := list(map[string]any{"limit": 1, "since": from.Format(time.RFC3339)})
	assert.NotEmpty(t, page.NextSince)
	require.Len(t, page.Verdicts, 1)
	assert.Equal(t, "second look", page.Verdicts[0].Summary)
	assert.Equal(t, "WORK-1", page.Verdicts[0].TaskKey)
	require.NotEmpty(t, page.NextBefore)

	log.EXPECT().ProjectVerdicts(mock.Anything, since(from, 0, second.ID)).Return([]*task.ProjectVerdict{first}, false, nil).Once()
	older := list(map[string]any{"before": page.NextBefore})
	require.Len(t, older.Verdicts, 1)
	assert.Equal(t, map[string]int{"blocker": 1, "nit": 2}, older.Verdicts[0].Points)
	assert.Empty(t, older.NextBefore)
	assert.Empty(t, older.NextSince, "only the first page says from when to look next")
	r.refused("list_verdicts", map[string]any{"project_key": "WORK", "before": "2026-12-24"})
	r.refused("list_verdicts", map[string]any{"project_key": "WORK", "limit": 201})

	report := &taskmodel.Comment{ID: bson.NewObjectID(), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Summary: "built", Commits: []taskmodel.CommitRef{{SHA: "a1b2c3d4"}}}}
	first.Comment.Review.FollowUps = []taskmodel.ReviewPoint{{Severity: "should", What: "no test"}, {Severity: "nit", What: "small typo"}}
	log.EXPECT().TaskHistory(mock.Anything, r.work.ID).Return([]*taskmodel.Comment{report, &first.Comment}, true, nil).Once()
	h := r.must("review_history", map[string]any{"task_key": "WORK-1"})
	for _, want := range []string{`"kind":"report"`, `"state":"ready_for_review"`, `"summary":"built"`, `"commits":["a1b2c3d4"]`, `"kind":"verdict"`, `"more":true`} {
		assert.Contains(t, h, want)
	}
	assert.Contains(t, h, "small typo", "a nit made no task: the history has it")
	assert.NotContains(t, h, "no test")
}
