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

type turnFirst func()

func (first turnFirst) Do(ctx context.Context, _ string, work func(context.Context) error) error {
	first()
	return work(ctx)
}

// The round of a hosted verdict is counted in its turn, after what was stored before it.
func TestVerdicts_AnotherReviewStoresFirst(t *testing.T) {
	d, run, round := newDesk(tasktier.HoldsBoth), bson.NewObjectID(), 1
	d.r.Attempts = []Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}
	var got *taskmodel.Review
	v := &Verdicts{Store: settled(t, d, &got), Wake: func(context.Context, bson.ObjectID) error { return nil }, Log: zap.NewNop(),
		Turns: turnFirst(func() { round = 2 }),
		Round: func(context.Context, *Record) (int, error) { return round, nil }}
	back := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyNow, What: "it breaks"}}}

	require.NoError(t, v.Settle(t.Context(), d.r.ID, run, back, 0))

	assert.Equal(t, taskmodel.ReviewOK, got.Verdict)
	assert.Len(t, got.FollowUps, 1)
}

// The runner did not hear that its verdict was stored and posts it again.
func TestVerdicts_ARetryOfTheRunIsAccepted(t *testing.T) {
	d, run := newDesk(tasktier.HoldsBoth), bson.NewObjectID()
	d.r.Attempts = []Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}
	d.r.State, d.r.Verdict = StateOK, &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "again"}
	var got *taskmodel.Review
	woken := 0
	v := &Verdicts{Store: settled(t, d, &got), Wake: func(context.Context, bson.ObjectID) error { woken++; return nil }, Log: zap.NewNop()}

	require.NoError(t, v.Settle(t.Context(), d.r.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "again"}, 0))

	assert.Nil(t, got, "nothing is written")
	assert.Equal(t, 1, woken)
}
