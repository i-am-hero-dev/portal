package mcpserver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// review_task stores what the reviewer says, and back moves a task in review to
// in_progress.
func TestMCP_ReviewTask_BackSendsTheTaskToWork(t *testing.T) {
	v := newRVRig(t)
	v.hasNot("HOME-1")
	stored := v.stores()
	v.updates(v.work, func(in *task.UpdateInput) bool {
		return in.Status != nil && *in.Status == taskmodel.StatusInProgress && !in.Checkoff
	}, func() { v.work.Status = taskmodel.StatusInProgress })
	v.serve()

	args := v.verdict("", "back")
	delete(args, "points")
	assert.Contains(t, v.refused("review_task", args), "at least one point")
	text := v.must("review_task", map[string]any{
		"task_key": "WORK-1", "verdict": "back", "summary": "two problems on the phone",
		"points": []map[string]any{
			{"likelihood": "now", "severity": "blocker", "where": "runners at 390px", "what": "Remove overlaps the path", "fix": "own row"},
			{"likelihood": "sometimes", "severity": "nit", "what": "typo in the hint"},
		},
		"checked": []string{"prod 390 light"}, "not_checked": []string{"iPhone"},
	})
	assert.Contains(t, text, `"status":"in_progress"`)
	require.NotEmpty(t, stored.review.Points)
	assert.Equal(t, "runners at 390px", stored.review.Points[0].Where)
	assert.Equal(t, []string{"prod 390 light"}, stored.review.Checked)
	assert.Equal(t, []string{"iPhone"}, stored.review.NotChecked)

	assert.NotEmpty(t, v.refused("review_task", map[string]any{"task_key": "WORK-1", "verdict": "maybe", "summary": "x"}))
	assert.NotEmpty(t, v.refused("review_task", map[string]any{"task_key": "HOME-1", "verdict": "ok", "summary": "x"}), "a task outside the area stays closed")
}

// get_task returns every review, newest first, without asking for comments.
func TestMCP_ReviewTask_SeveralReviewsInGetTask(t *testing.T) {
	v := newRVRig(t)
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	said := func(minute int, r *taskmodel.Review) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: v.work.ID, Type: taskmodel.CommentReview, AuthorType: "agent", AuthorName: "work agent", AuthorID: "t#s1", CreatedAt: at.Add(time.Duration(minute) * time.Minute), Review: r}
	}
	v.said = []*taskmodel.Comment{
		said(1, &taskmodel.Review{
			Verdict: taskmodel.ReviewBack, Summary: "two problems on the phone", NotChecked: []string{"iPhone"},
			Points: []taskmodel.ReviewPoint{{Severity: "blocker", Where: "runners at 390px", What: "Remove overlaps the path"}},
		}),
		said(2, &taskmodel.Review{
			Verdict: taskmodel.ReviewOK, Summary: "fixed, looks right", SHA: rvSHA,
			Answers: []taskmodel.ScenarioResult{{ID: "S1", Result: "pass", Evidence: "git log: 41 commits"}},
		}),
	}
	rec, _ := v.rvRecord("none")
	v.asked(rec)
	v.tasks.Service.EXPECT().DescriptionHistory(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	v.serve()

	text := v.must("get_task", map[string]any{"task_key": "WORK-1"})
	newest, older := strings.Index(text, "fixed, looks right"), strings.Index(text, "two problems on the phone")
	require.True(t, newest >= 0 && older >= 0, text)
	assert.Less(t, newest, older)
	for _, want := range []string{
		`"reviews":[`, `"severity":"blocker"`, `"where":"runners at 390px"`, `"not_checked":["iPhone"]`, `"by":"work agent"`,
		"git log: 41 commits", `"session":"` + rvCodex + `"`, `"sha":"` + rvSHA + `"`,
	} {
		assert.Contains(t, text, want)
	}
}

// An ok with a step that only production allows counts, and its follow_ups are filed on
// the commit that was read before the verdict is stored.
func TestReviewTask_AnOkWithAStepAfterTheDeploy(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	step := "After the deploy: set the project to the new setting."
	followUps := mocks.NewFollowUps(t)
	followUps.EXPECT().File(mock.Anything, mock.MatchedBy(func(s *taskmodel.Task) bool { return s.Key == "WORK-1" }), rvSHA,
		mock.MatchedBy(func(ps []taskmodel.ReviewPoint) bool { return len(ps) == 1 && ps[0].What == step })).Return("WORK-7", nil).Once()
	v.cfg.FollowUps = followUps
	stored := v.stores()
	v.answered(id, rvSHA)
	v.serve()

	args := v.verdict(id, "ok")
	args["follow_ups"] = rvFinding("should", step)
	assert.Contains(t, v.must("review_task", args), `"follow_up_task":"WORK-7"`)
	assert.True(t, stored.review.Accepts(), "the ok counts")
	assert.Equal(t, "WORK-7", stored.review.FollowUpTask)
}
