package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_Reads(t *testing.T) {
	seen := func(ago time.Duration) func(*CommitReviews, *epicDesk, *taskmodel.Task) {
		return func(s *CommitReviews, d *epicDesk, _ *taskmodel.Task) {
			at := s.Now().Add(-ago)
			d.machines[1].LastSeenAt = &at
		}
	}
	for name, c := range map[string]struct {
		change func(*CommitReviews, *epicDesk, *taskmodel.Task)
		want   bool
	}{
		"a machine hosts Codex":      {seen(time.Minute), true},
		"it sleeps for the night":    {seen(8 * time.Hour), true},
		"it is gone":                 {seen(25 * time.Hour), false},
		"no machine hosts Codex":     {func(_ *CommitReviews, d *epicDesk, _ *taskmodel.Task) { d.machines = d.machines[2:] }, false},
		"Codex did part of the work": {func(_ *CommitReviews, d *epicDesk, t *taskmodel.Task) { d.worked = []bson.ObjectID{t.ID} }, false},
	} {
		s, d, _, _, in := commitSetup(t)
		c.change(s, d, in.Task)
		got, err := s.Reads(actor.WithOwner(tenant.Set(t.Context(), "alice"), "bob"), in.Task)
		require.NoError(t, err, name)
		assert.Equal(t, c.want, got, name)
		assert.Equal(t, "bob", d.person)
	}
}

// A Claude run that reviews the work of Codex waits at the same limit of backs.
func TestReviewRuns_WaitForTheLimitOfBacks(t *testing.T) {
	s, st, plan, r := reviewDesk(t)
	s.Rounds = func(context.Context, bson.ObjectID) error { return &reaction.NotNow{Why: "sent back 3 times today"} }
	var later *reaction.NotNow
	require.ErrorAs(t, s.Start(tenant.Set(t.Context(), "alice"), r, &reaction.Attempt{RunID: bson.NewObjectID()}), &later)
	assert.Nil(t, st.run)
	assert.Zero(t, plan.taken)
}
