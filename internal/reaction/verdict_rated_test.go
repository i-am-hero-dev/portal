package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The verdict of a checker goes by the rules of review_task; one of an older runner,
// without ratings, by the rule from before.
func TestSettle_RatedFindings(t *testing.T) {
	for name, tc := range map[string]struct {
		severity, likelihood, harm string
		round                      int
		want                       string
	}{
		"rare":                {taskmodel.SeverityShould, taskmodel.LikelyTheoretical, "", 1, taskmodel.ReviewOK},
		"now":                 {taskmodel.SeverityShould, taskmodel.LikelyNow, "", 1, taskmodel.ReviewBack},
		"now, second":         {taskmodel.SeverityShould, taskmodel.LikelyNow, "", 2, taskmodel.ReviewOK},
		"a blocker, third":    {taskmodel.SeverityBlocker, taskmodel.LikelyNow, "", 3, taskmodel.ReviewBack},
		"lost data, third":    {taskmodel.SeverityShould, taskmodel.LikelyTheoretical, taskmodel.HarmDataLoss, 3, taskmodel.ReviewBack},
		"older runner, third": {taskmodel.SeverityShould, "", "", 3, taskmodel.ReviewOK},
	} {
		d, run := newDesk(tasktier.HoldsBoth), bson.NewObjectID()
		d.r.Attempts = []Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}
		var got *taskmodel.Review
		v := &Verdicts{Store: settled(t, d, &got), Wake: func(context.Context, bson.ObjectID) error { return nil }, Log: zap.NewNop(),
			Round: func(context.Context, *Record) (int, error) { return tc.round, nil }}
		back := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{{Severity: tc.severity, Likelihood: tc.likelihood, Harm: tc.harm, What: "no test"}}}
		require.NoError(t, v.Settle(t.Context(), d.r.ID, run, back, 0), name)
		assert.Equal(t, tc.want, got.Verdict, name)
		assert.Equal(t, tc.want == taskmodel.ReviewOK, len(got.FollowUps) == 1, name)
		again := *got
		assert.Equal(t, tc.round, again.Round, name)
		require.NoError(t, again.Normalize(), name)
		assert.Equal(t, tc.want, again.Verdict, name)
	}
}
