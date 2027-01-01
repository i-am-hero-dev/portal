package wire

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A commit that no report names and that is only on main by now is the release's: what is
// likely now holds it, whatever the task had before.
func TestStandsRound_ACommitOfMainIsTheReleases(t *testing.T) {
	const sha = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	task := bson.NewObjectID()
	comments := taskmocks.NewCommentStorage(t)
	comments.EXPECT().FindByTaskID(mock.Anything, task).Return([]*taskmodel.Comment{{ID: bson.NewObjectID(), Type: taskmodel.CommentReview, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK}}}, nil)
	deliveries := deliverymocks.NewHolders(t)
	deliveries.EXPECT().Find(mock.Anything, task).Return(&deliverymodel.Delivery{TaskID: task, TaskKey: "DEMO-1",
		Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: sha, OnDefault: true}}}, nil)
	deliveries.EXPECT().Holding(mock.Anything, sha).Return(nil, delivery.ErrNotFound).Maybe()

	got, err := (&okStands{Comments: comments, Deliveries: deliveries}).round(t.Context(), &reaction.Record{TenantID: "alice", TaskID: task, SHA: sha})

	require.NoError(t, err)
	assert.Equal(t, 1, got)
}
