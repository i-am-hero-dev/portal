package service

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// reviewsOf is what the storage answers: the first runs of the task that keep says, limit at most.
func reviewsOf(newestFirst []*model.Run, taskID bson.ObjectID, limit int64, keep func(*model.CommitReview) bool) []*model.Run {
	out := slices.DeleteFunc(slices.Clone(newestFirst), func(r *model.Run) bool { return r.TaskID != taskID || !keep(r.CommitReview) })
	if limit == 0 {
		return out
	}
	return out[:min(int64(len(out)), limit)]
}

// Reviews of another commit that gave no verdict hold nobody back from this one.
func TestCommitReviews_SilentRunsOfAnotherCommit(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	silent := func() *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TaskID: in.Task.ID, State: model.RunFailed, CommitReview: &model.CommitReview{SHA: "ffffffffffff"}}
	}
	st.before = []*model.Run{silent(), silent(), silent()}
	ctx := tenant.Set(t.Context(), "alice")
	require.NoError(t, s.Ready(ctx, in.Task, reviewedSHA))
	assert.Equal(t, reviewedSHA, st.askedSHA)
	require.NoError(t, s.Start(ctx, in))
	assert.Equal(t, reviewedSHA, st.run.CommitReview.SHA)
}
