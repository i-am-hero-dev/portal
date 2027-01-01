package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/tenant"
)

// The code comes once, with the start of the session; later reports leave it.
func TestCommitReviews_TheVerdictCodeOfTheRunner(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	reviews := &service.CommitReviews{}
	n.svc.SetCommitReviews(reviews)
	ctx := tenant.Set(n.ctx, "alice")
	code := func() string {
		t.Helper()
		got, err := reviews.VerdictCode(ctx, n.run.ID)
		require.NoError(t, err)
		return got
	}
	start := &runner.Report{Number: 1, State: model.RunRunning, KeeperSession: true, SessionID: numberedSession, VerdictCode: "a1b2c3d4"}
	_, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), start)
	require.NoError(t, err)
	require.Nil(t, n.stored().CommitReview, "a run that reviews no commit has none")
	require.Empty(t, code())

	n.book.row(n.run.ID).CommitReview = &model.CommitReview{ReviewID: bson.NewObjectID(), SHA: "1111111"}
	require.Empty(t, code(), "an older runner")
	start.Number = 2
	_, err = n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), start)
	require.NoError(t, err)
	require.Equal(t, "a1b2c3d4", code())
	n.report(3, model.RunRunning, "")
	require.Equal(t, "a1b2c3d4", code())
	require.Equal(t, "1111111", n.stored().CommitReview.SHA)

	start.Number, start.VerdictCode = 4, strings.Repeat("a", 65)
	_, err = n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), start)
	require.ErrorIs(t, err, runner.ErrBadRunReport)
}
