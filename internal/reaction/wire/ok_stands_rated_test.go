//go:build integration

package wire

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// What a checker found and does not send the task back gets a task once, after its verdict
// was stored; an ok made of a back leaves the back of another reviewer.
func TestOKStands_FollowUpsAreFiledOnce(t *testing.T) {
	const sha, before = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3", "d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4"
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	comments, say := talk(t)
	files, filed := filing(t)
	s := &okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliverymocks.NewHolders(t), FollowUps: files}
	sentBack := func(at string) {
		say(&taskmodel.Comment{Type: taskmodel.CommentReview, AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "no", SHA: at, Points: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityBlocker, What: "it breaks"}}}})
	}
	sentBack(before)
	say(reported(sha))
	given := func(review, want string) *reaction.Record {
		r := asked(task, sha)
		r.Review = review
		n, err := s.round(ctx, r)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "the back on this commit is the round itself")
		return settle(t, Stands{s}, r, rarely(), want)
	}

	got := given(tasktier.ReviewSecurity, reaction.StateOK)
	assert.False(t, got.Verdict.Late)
	assert.Empty(t, *filed, "only a stored verdict files")
	require.NoError(t, s.apply(ctx, got, got.Verdict), "the waiter files it when it posts it")
	assert.Equal(t, "DEMO-2", got.Verdict.FollowUpTask)
	require.Len(t, *filed, 1)
	*filed = nil
	require.NoError(t, s.apply(ctx, got, got.Verdict), "and again after a lost answer")
	assert.Empty(t, *filed)

	got.Verdict.FollowUps = append(got.Verdict.FollowUps, taskmodel.ReviewPoint{Severity: "should", What: "another"})
	require.NoError(t, s.apply(ctx, got, got.Verdict))
	require.Len(t, *filed, 1)
	require.Equal(t, "another", (*filed)[0].What)
	*filed = nil
	sentBack(sha)
	left := given(tasktier.ReviewCheck, reaction.StateBack)
	assert.True(t, left.Verdict.Late, "the back of the other reviewer stands")
	assert.Empty(t, *filed)
	require.NoError(t, s.apply(ctx, left, left.Verdict))
	assert.Len(t, *filed, 1, "and the finding is filed all the same, when it is posted")
}
