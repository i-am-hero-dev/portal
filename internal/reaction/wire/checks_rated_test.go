package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
)

// The findings of a check run by their rating, in the round of the task they are given in.
func TestChecks_ByRating(t *testing.T) {
	point := func(severity, likelihood, harm, what string) taskmodel.ReviewPoint {
		return taskmodel.ReviewPoint{Severity: severity, Likelihood: likelihood, Harm: harm, What: what}
	}
	now := point(taskmodel.SeverityBlocker, taskmodel.LikelyNow, "", "it breaks")
	sometimes := point(taskmodel.SeverityBlocker, taskmodel.LikelySometimes, "", "after a restart")
	rare := point(taskmodel.SeverityShould, taskmodel.LikelyTheoretical, "", "a rare order")
	lost := point(taskmodel.SeverityShould, taskmodel.LikelyTheoretical, taskmodel.HarmDataLoss, "it is lost")
	gone := point(taskmodel.SeverityShould, taskmodel.LikelySometimes, "", "Regression: it is gone") // the runner makes this of a nit
	older := point(taskmodel.SeverityShould, "", "", "no test")
	red := point(taskmodel.SeverityNit, taskmodel.LikelyNow, "", "the default branch is red")
	for name, tc := range map[string]struct {
		round         int
		points        []taskmodel.ReviewPoint
		verdict       string
		kept, further int
	}{
		"mixed, first":              {1, []taskmodel.ReviewPoint{now, sometimes, rare}, taskmodel.ReviewBack, 1, 2},
		"mixed, second":             {2, []taskmodel.ReviewPoint{now, sometimes, rare}, taskmodel.ReviewBack, 1, 2},
		"rare only":                 {1, []taskmodel.ReviewPoint{sometimes, rare}, taskmodel.ReviewOK, 0, 2},
		"now, third":                {3, []taskmodel.ReviewPoint{now}, taskmodel.ReviewBack, 1, 0},
		"lost data, third":          {3, []taskmodel.ReviewPoint{lost}, taskmodel.ReviewBack, 1, 0},
		"a regression, third":       {3, []taskmodel.ReviewPoint{gone}, taskmodel.ReviewBack, 1, 0},
		"older runner, first":       {1, []taskmodel.ReviewPoint{older}, taskmodel.ReviewBack, 1, 0},
		"older runner, third":       {3, []taskmodel.ReviewPoint{older}, taskmodel.ReviewOK, 0, 1},
		"a red branch and a defect": {1, []taskmodel.ReviewPoint{red, now}, taskmodel.ReviewBack, 2, 0},
		"a red branch and a rarity": {1, []taskmodel.ReviewPoint{red, rare}, taskmodel.ReviewOK, 1, 1},
	} {
		d := &checkDesk{}
		for i := range tc.round {
			d.said = append(d.said, &taskmodel.Comment{Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: string(rune('a'+i)) + "1b2c3d4"}}}})
			if i < tc.round-1 {
				d.said = append(d.said, &taskmodel.Comment{AuthorID: "runner", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}})
			}
		}
		r := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: tc.points}
		c, err := (&Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: d, Log: zap.NewNop()}).CreateReview(t.Context(), checkedTask, r)
		require.NoError(t, err, name)
		assert.Same(t, r, c.Review, "%s: the caller moves the task by the verdict that is stored", name)
		assert.Equal(t, tc.verdict, r.Verdict, name)
		assert.Len(t, r.Points, tc.kept, name)
		assert.Len(t, r.FollowUps, tc.further, name)
		assert.Len(t, d.filed, tc.further, name)
	}
}

// awayOnce cannot file the first time.
type awayOnce struct {
	*checkDesk
	tried bool
}

func (a *awayOnce) FileVerdict(ctx context.Context, t *taskmodel.Task, verdict, sha string, points []taskmodel.ReviewPoint) (string, error) {
	if !a.tried {
		a.tried = true
		return "", errors.New("redis is away")
	}
	return a.checkDesk.FileVerdict(ctx, t, verdict, sha, points)
}

// Only a stored verdict files its follow-ups: a verdict that could not be stored files
// nothing. A filing that fails after it was stored leaves the verdict, with its points
// and without their task, and the runner is told it was stored, so it posts no copy.
func TestChecks_FilingAfterTheVerdict(t *testing.T) {
	d := &checkDesk{refuse: errors.New("mongo is away")}
	c := &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: &awayOnce{checkDesk: d}, Log: zap.NewNop()}
	_, err := c.CreateReview(t.Context(), checkedTask, rarely())
	require.ErrorContains(t, err, "mongo is away")
	assert.Empty(t, d.filed, "no follow-up task without a stored verdict")

	d.refuse = nil
	got, err := c.CreateReview(t.Context(), checkedTask, rarely())
	require.NoError(t, err, "the verdict is stored")
	require.Len(t, d.said, 1)
	assert.Empty(t, d.filed)
	assert.Empty(t, got.Review.FollowUpTask)
	assert.Len(t, got.Review.FollowUps, 1, "its point is kept in the verdict")
	assert.Len(t, got.Review.Unfiled, 1, "and is still to file")

	got, err = c.CreateReview(t.Context(), checkedTask, rarely())
	require.NoError(t, err)
	assert.Len(t, d.filed, 1)
	assert.Equal(t, []string{"DEMO-2"}, d.marked)
	assert.Equal(t, "DEMO-2", got.Review.FollowUpTask)
	assert.Empty(t, got.Review.Unfiled)
}

func rarely() *taskmodel.Review {
	return &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{
		{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyTheoretical, What: "a rare order"}}}
}
