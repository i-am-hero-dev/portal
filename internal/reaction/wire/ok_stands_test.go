//go:build integration

package wire

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// The verdict of a run beside an ok is a later round: a should-only back is stored as an ok,
// and every should of it is filed once the verdict is posted.
func TestOKStands(t *testing.T) {
	const sha = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	ctx, r := tenant.Set(t.Context(), "alice"), asked(bson.NewObjectID(), sha)
	comments, say := talk(t)
	files, filed := filing(t)
	o := &okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliverymocks.NewHolders(t), FollowUps: files}
	points := make([]taskmodel.ReviewPoint, 20)
	for i := range points {
		points[i] = taskmodel.ReviewPoint{Likelihood: "now", Severity: taskmodel.SeverityShould, What: fmt.Sprintf("no test %d", i)}
	}
	say(reported(sha))
	back := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points, FollowUps: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, What: "a typo"}}}

	same := *back
	require.NoError(t, o.apply(ctx, r, &same))
	assert.Equal(t, taskmodel.ReviewBack, same.Verdict, "no ok yet")

	say(&taskmodel.Comment{Type: taskmodel.CommentReview, AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: sha, Summary: "fine"}})
	*filed = nil
	got := settle(t, Stands{o}, r, back, reaction.StateOK)
	assert.Empty(t, *filed, "only a stored verdict files")
	assert.Equal(t, taskmodel.ReviewOK, got.Verdict.Verdict)
	assert.Equal(t, 2, got.Verdict.Round)
	assert.Empty(t, got.Verdict.Points)
	assert.Empty(t, got.Verdict.FollowUpTask)
	posted := *got.Verdict
	require.NoError(t, o.apply(ctx, got, &posted), "the workflow files it when it posts it")
	assert.Len(t, *filed, 20)
	for _, p := range *filed {
		assert.NotEqual(t, taskmodel.SeverityNit, p.Severity)
	}
	assert.Equal(t, "DEMO-2", posted.FollowUpTask)
	assert.NoError(t, posted.Normalize())
}

// A run that was started at a commit of another task's branch: its verdict names no commit
// and holds nothing.
func TestOKStands_ABackAtACommitOfAnotherTask(t *testing.T) {
	const sha = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	ctx, task := tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	r := asked(task, sha)
	comments, say := talk(t)
	files, filed := filing(t)
	deliveries := deliverymocks.NewHolders(t)
	deliveries.EXPECT().Find(mock.Anything, task).Return(nil, delivery.ErrNotFound) // for the round and for the verdict
	deliveries.EXPECT().Holding(mock.Anything, sha).Return([]deliverymodel.Delivery{{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2",
		PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 2, State: deliverymodel.PROpen, Branch: "hero/DEMO-2", HeadSHA: sha}}}}, nil)
	o := &okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliveries, FollowUps: files}
	back := taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "wrong commit", Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: taskmodel.SeverityBlocker, What: "it is of another task"}}}

	got := settle(t, Stands{o}, r, &back, reaction.StateBack)
	assert.True(t, got.Verdict.Late && got.Verdict.Foreign)
	assert.Empty(t, got.Verdict.SHA)
	assert.Empty(t, *filed)
	assert.False(t, got.HoldsClose() || got.HoldsMerge())

	// The report of the task names the commit: it is work of this one too.
	say(reported(sha))
	same := back
	require.NoError(t, o.apply(ctx, r, &same))
	assert.False(t, same.Late)
}

// An ok there is set aside as well.
func TestOKStands_AnOKAtACommitOfAnotherTask(t *testing.T) {
	const sha = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	ctx := tenant.Set(t.Context(), "alice")
	stands := func(t *testing.T, own *deliverymodel.Delivery) (*okStands, bson.ObjectID, func(*taskmodel.Comment)) {
		id, deliveries := bson.NewObjectID(), deliverymocks.NewHolders(t)
		if own == nil {
			deliveries.EXPECT().Find(mock.Anything, id).Return(nil, delivery.ErrNotFound)
			deliveries.EXPECT().Holding(mock.Anything, sha).Return([]deliverymodel.Delivery{{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2",
				Branches: []deliverymodel.Branch{{Repo: "acme/shop", Name: "hero/DEMO-2", LastSHA: sha}}}}, nil)
		} else {
			own.TaskID = id
			deliveries.EXPECT().Find(mock.Anything, id).Return(own, nil)
		}
		comments, say := talk(t)
		files, _ := filing(t)
		return &okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliveries, FollowUps: files}, id, say
	}
	t.Run("on the branch of another one", func(t *testing.T) {
		s, id, _ := stands(t, nil)
		ok := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine", SHA: sha}
		require.NoError(t, s.apply(ctx, &reaction.Record{TenantID: "alice", TaskID: id, SHA: sha}, ok))
		assert.True(t, ok.Foreign)
		assert.False(t, ok.Accepts())
		assert.Empty(t, ok.SHA)
		assert.Empty(t, ok.About)
	})
	t.Run("on main, and its message names the task", func(t *testing.T) { // the release reads the verdict
		s, id, say := stands(t, &deliverymodel.Delivery{TaskKey: "DEMO-1", Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: sha, OnDefault: true}}})
		for _, v := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
			about := &taskmodel.Review{Verdict: v, Summary: "read it"}
			require.NoError(t, s.apply(ctx, &reaction.Record{TenantID: "alice", TaskID: id, SHA: sha}, about))
			assert.Equal(t, sha, about.About)
			assert.True(t, about.Foreign)
			assert.Empty(t, about.SHA)
			say(&taskmodel.Comment{Type: taskmodel.CommentReview, AuthorID: "tok#s1", Review: about})
		}

		say(reported(sha)) // before the next verdict comes
		for _, v := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
			for forRelease, about := range map[bool]string{true: sha, false: ""} {
				r := &taskmodel.Review{Verdict: v, Summary: "read it"}
				require.NoError(t, s.apply(ctx, &reaction.Record{TenantID: "alice", TaskID: id, SHA: sha, ForRelease: forRelease}, r))
				assert.Equal(t, about, r.About)
				assert.Equal(t, forRelease, r.Foreign)
			}
		}
	})
	t.Run("the head of the task's own pull request by now", func(t *testing.T) {
		s, id, _ := stands(t, &deliverymodel.Delivery{TaskKey: "DEMO-3", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 3, State: deliverymodel.PROpen, Branch: "hero/DEMO-3", HeadSHA: sha}}})
		for _, forRelease := range []bool{true, false} {
			r := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "read it"}
			require.NoError(t, s.apply(ctx, &reaction.Record{TenantID: "alice", TaskID: id, SHA: sha, ForRelease: forRelease}, r))
			assert.Equal(t, forRelease, r.Foreign)
		}
	})
}
