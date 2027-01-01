package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// turnFirst is the lock as another writer leaves it: first runs before the caller's work,
// and its error says that the lock was not got.
type turnFirst func() error

func (first turnFirst) Do(ctx context.Context, _ string, work func(context.Context) error) error {
	if err := first(); err != nil {
		return err
	}
	return work(ctx)
}

func shouldBack() *taskmodel.Review {
	return &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{itBreaks}}
}

func checksOf(t *testing.T, d *checkDesk) *Checks {
	return &Checks{Comments: d, Marks: d.marks(t), Tasks: d, FollowUps: d, Log: zap.NewNop()}
}

func TestChecks_AnotherReviewStoresFirst(t *testing.T) {
	d := &checkDesk{}
	c := checksOf(t, d)
	c.Turns = turnFirst(func() error {
		d.said = append(d.said, &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK}})
		return nil
	})
	r := shouldBack()

	_, err := c.CreateReview(t.Context(), bson.NewObjectID().Hex(), r)

	require.NoError(t, err)
	assert.Equal(t, taskmodel.ReviewOK, r.Verdict)
	assert.Len(t, d.filed, 1, "the should is a follow-up")
}

func TestChecks_ARetryReturnsTheStoredVerdict(t *testing.T) {
	run := bson.NewObjectID()
	stored := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "as stored"}
	d := &checkDesk{said: []*taskmodel.Comment{{ID: run, Review: stored}}}
	r := shouldBack()

	_, err := checksOf(t, d).CreateReview(taskmodel.WithReviewFiling(t.Context(), run), bson.NewObjectID().Hex(), r)

	require.NoError(t, err)
	assert.Equal(t, "as stored", r.Summary)
	assert.Len(t, d.said, 1)
}

func TestChecks_NoLockStoresNothing(t *testing.T) {
	d := &checkDesk{}
	c := checksOf(t, d)
	c.Turns = turnFirst(func() error { return errors.New("redis is down") })

	_, err := c.CreateReview(t.Context(), bson.NewObjectID().Hex(), shouldBack())

	require.ErrorContains(t, err, "redis is down")
	assert.Empty(t, d.said)
}

// A runner posts once, so its turn is asked for again while another one holds it.
func TestForRunners_AsksAgainWhileBusy(t *testing.T) {
	asked, ran := 0, 0
	turns := ForRunners(turnFirst(func() error {
		if asked++; asked < 3 {
			return errx.Conflict("busy")
		}
		return nil
	}))

	require.NoError(t, turns.Do(t.Context(), "a", func(context.Context) error { ran++; return nil }))

	assert.Equal(t, 3, asked)
	assert.Equal(t, 1, ran)
}
