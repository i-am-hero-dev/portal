//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func (s *TaskStorageSuite) reviewedTask(ctx context.Context, tenantID, key, gen string, at time.Time) *model.Task {
	t := s.newTask(tenantID, key, bson.NewObjectID())
	t.PRDReview = &model.PRDReview{State: model.PRDReviewPending, Gen: gen, At: at}
	s.Require().NoError(s.store.Create(ctx, t))
	return t
}

// A verdict is written once, and only for the run whose review is pending.
func (s *TaskStorageSuite) TestSettlePRDReview_IsCompareAndSet() {
	ctx := tenantCtx("tenant-a")
	t := s.reviewedTask(ctx, "tenant-a", "HERO-1", "g1", time.Now())

	won, err := s.store.SettlePRDReview(ctx, t.ID, "other", &model.PRDReview{State: model.PRDReviewFits, At: time.Now()})
	s.Require().NoError(err)
	s.False(won, "another run's result is refused")

	won, err = s.store.SettlePRDReview(ctx, t.ID, "g1", &model.PRDReview{State: model.PRDReviewAgainst, Reason: "no", At: time.Now()})
	s.Require().NoError(err)
	s.True(won)
	won, err = s.store.SettlePRDReview(ctx, t.ID, "g1", &model.PRDReview{State: model.PRDReviewFits, At: time.Now()})
	s.Require().NoError(err)
	s.False(won, "a second delivery changes nothing")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.PRDReviewAgainst, got.PRDReview.State)
	s.Equal("g1", got.PRDReview.Gen)
	s.False(got.PRDReview.Applied)

	s.Require().NoError(s.store.MarkPRDReviewApplied(ctx, t.ID, "g1"))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(got.PRDReview.Applied)
}

func (s *TaskStorageSuite) TestPRDReviewStorage_NoTenantIsRefused() {
	bare := context.Background()
	_, err := s.store.SettlePRDReview(bare, bson.NewObjectID(), "g", &model.PRDReview{})
	s.Equal(401, errx.HTTPStatus(err))
	s.Equal(401, errx.HTTPStatus(s.store.MarkPRDReviewApplied(bare, bson.NewObjectID(), "g")))
}

// A reversal writes only over a verdict that changed the task, once.
func (s *TaskStorageSuite) TestSwapPRDReview_OnlyFromTheGivenStatesOfTheSameRun() {
	ctx := tenantCtx("tenant-a")
	t := s.reviewedTask(ctx, "tenant-a", "HERO-1", "g1", time.Now())
	to := func() *model.PRDReview { return &model.PRDReview{State: model.PRDReviewReversed, At: time.Now()} }
	changed := []string{model.PRDReviewPartly, model.PRDReviewNotNow, model.PRDReviewAgainst}

	won, err := s.store.SwapPRDReview(ctx, t.ID, "g1", changed, to())
	s.Require().NoError(err)
	s.False(won, "a pending review has nothing to reverse")

	won, err = s.store.SettlePRDReview(ctx, t.ID, "g1", &model.PRDReview{State: model.PRDReviewNotNow, At: time.Now()})
	s.Require().NoError(err)
	s.Require().True(won)
	won, err = s.store.SwapPRDReview(ctx, t.ID, "other", changed, to())
	s.Require().NoError(err)
	s.False(won, "another run's gen")
	won, err = s.store.SwapPRDReview(ctx, t.ID, "g1", changed, to())
	s.Require().NoError(err)
	s.True(won)
	won, err = s.store.SwapPRDReview(ctx, t.ID, "g1", changed, to())
	s.Require().NoError(err)
	s.False(won, "reversed once")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.PRDReviewReversed, got.PRDReview.State)

	// Putting the verdict back works from the reversed state only.
	won, err = s.store.SwapPRDReview(ctx, t.ID, "g1", []string{model.PRDReviewReversed}, &model.PRDReview{State: model.PRDReviewNotNow, At: time.Now()})
	s.Require().NoError(err)
	s.True(won)
}

// The second look picks open tasks judged against an older PRD, once per PRD,
// and lists the projects to look at across tenants.
func (s *TaskStorageSuite) TestPRDRecheck_PicksStaleOpenTasksOncePerPRD() {
	ctx := tenantCtx("tenant-a")
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Millisecond)
	newPRD := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	t := s.reviewedTask(ctx, "tenant-a", "HERO-1", "g1", time.Now())
	won, err := s.store.SettlePRDReview(ctx, t.ID, "g1", &model.PRDReview{State: model.PRDReviewFits, At: time.Now(), PRDAt: &old})
	s.Require().NoError(err)
	s.Require().True(won)

	refs, err := s.store.PRDReviewedProjects(context.Background())
	s.Require().NoError(err)
	s.Require().NotEmpty(refs)

	got, err := s.store.StalePRDReviews(ctx, t.ProjectID, newPRD, 10)
	s.Require().NoError(err)
	s.Require().Len(got, 1)

	ok, err := s.store.ProposePRDReview(ctx, t.ID, "g1", &model.PRDProposal{State: model.PRDReviewAgainst, At: time.Now(), PRDAt: newPRD})
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.ProposePRDReview(ctx, t.ID, "other", &model.PRDProposal{State: model.PRDReviewFits, At: time.Now(), PRDAt: newPRD})
	s.Require().NoError(err)
	s.False(ok, "another run's gen")

	got, err = s.store.StalePRDReviews(ctx, t.ProjectID, newPRD, 10)
	s.Require().NoError(err)
	s.Empty(got, "looked at for this PRD")
	got, err = s.store.StalePRDReviews(tenantCtx("tenant-b"), t.ProjectID, time.Now(), 10)
	s.Require().NoError(err)
	s.Empty(got, "another tenant sees nothing")

	rows, err := s.store.PRDReviewedSince(context.Background(), time.Now().Add(-time.Hour))
	s.Require().NoError(err)
	s.NotEmpty(rows)
}
