package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// usedUp is a budget of reviews that is spent.
type usedUp struct {
	gate  *svcmocks.OrchestratorGate
	mock  *svcmocks.ReviewBudget
	asked []bson.ObjectID
}

func newUsedUp(t *testing.T) *usedUp {
	t.Helper()
	u := &usedUp{gate: svcmocks.NewOrchestratorGate(t), mock: svcmocks.NewReviewBudget(t)}
	stopped := func(_ context.Context, projectID bson.ObjectID) error {
		u.asked = append(u.asked, projectID)
		return errx.Conflict("reviews stopped")
	}
	u.gate.EXPECT().MayReview(mock.Anything, mock.Anything).RunAndReturn(stopped).Maybe()
	u.mock.EXPECT().MayReview(mock.Anything, mock.Anything).RunAndReturn(stopped).Maybe()
	return u
}

// At the limit of the reviews neither a review of a commit nor one of a tier
// starts, and none takes a run of the day's allowance. One that is there already goes on.
func TestReviews_StopAtTheirBudget(t *testing.T) {
	ctx, project := tenant.Set(t.Context(), "alice"), bson.NewObjectID()

	commits, _, st, plan, in := commitSetup(t)
	in.Task.ProjectID = project
	b := newUsedUp(t)
	runs := &Runs{commitReviews: commits}
	runs.SetOrchestratorGate(b.gate)
	var wait *reaction.NotNow
	err := commits.Ready(ctx, in.Task, reviewedSHA)
	require.ErrorAs(t, err, &wait)
	assert.Equal(t, "reviews stopped", wait.Why)
	assert.True(t, errx.IsDomainError(err), "start_review shows the reason to its caller")
	require.ErrorContains(t, commits.Start(ctx, in), "reviews stopped")
	assert.Nil(t, st.run)
	assert.Equal(t, []bson.ObjectID{project, project}, b.asked)
	commits.Budget = nil
	require.NoError(t, commits.Start(ctx, in))
	commits.Budget = b.mock
	require.NoError(t, commits.Start(ctx, in), "a repeat finds its run")
	assert.Equal(t, 1, plan.taken)

	tiers, tst, tplan, rec := reviewDesk(t)
	tiers.Budget = b.mock
	var no *reaction.NotNow
	require.ErrorAs(t, tiers.Start(ctx, rec, &reaction.Attempt{RunID: bson.NewObjectID()}), &no)
	assert.Equal(t, "reviews stopped", no.Why)
	assert.Nil(t, tst.run)
	assert.Zero(t, tplan.taken)
}

// It is asked for once per move to review, so the caller is told to ask again.
func TestEpicReviews_WaitsForTheBudget(t *testing.T) {
	ctx := tenant.Set(t.Context(), "alice")
	s, d, st, plan, epic := epicSetup(t)
	epic.ProjectID = bson.NewObjectID()
	b := newUsedUp(t)
	s.Budget = b.mock
	var no *reaction.NotNow
	require.ErrorAs(t, s.Start(ctx, epic, "bob"), &no)
	assert.Nil(t, st.run)
	assert.Zero(t, plan.taken)
	assert.Equal(t, []bson.ObjectID{epic.ProjectID}, b.asked)

	s.Budget = nil
	for range 2 {
		require.NoError(t, s.Start(ctx, epic, "bob"))
	}
	assert.Equal(t, 1, plan.taken)
	assert.Equal(t, epic.ProjectID, st.run.ReviewOf, "it counts for the project")
	s.Budget = b.mock
	require.NoError(t, s.Start(ctx, epic, "bob"), "a repeat finds its run")

	d.subs, st.run = nil, nil
	require.NoError(t, s.Start(ctx, epic, "bob"), "no epic waits for nothing")
}

func TestReviewRuns_NameTheirProject(t *testing.T) {
	s, st, _, rec := reviewDesk(t)
	rec.ProjectID = bson.NewObjectID()
	require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), rec, &reaction.Attempt{RunID: bson.NewObjectID()}))
	assert.Equal(t, rec.ProjectID, st.run.ReviewOf)
}
