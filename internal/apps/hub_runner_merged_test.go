package apps

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverysvcmocks "iamhero.dev/internal/delivery/service/mocks"
	"iamhero.dev/internal/runner/proto"
)

// deliveries is the delivery service over a mock of its storage.
func deliveries(t *testing.T, store *deliverymocks.Storage) *deliverysvc.Service {
	t.Helper()
	svc, err := deliverysvc.New(deliverysvc.Config{
		Storage: store, Tasks: deliverysvcmocks.NewTasks(t), Logger: zap.NewNop(),
		Routes: deliverysvcmocks.NewRepoRoutes(t), Installs: deliverysvcmocks.NewInstallations(t),
	})
	require.NoError(t, err)
	return svc
}

func TestMergedBranches_OnlyMergedWithBothCommits(t *testing.T) {
	record := deliverymodel.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1"}
	for i, pr := range []deliverymodel.PR{
		{State: deliverymodel.PRMerged, HeadSHA: "a1", MergeSHA: "b1"},
		{State: deliverymodel.PRMerged, MergeSHA: "b2"}, // recorded before the hub kept the last commit
		{State: deliverymodel.PRClosed, HeadSHA: "a3", MergeSHA: "b3"},
		{State: "open", HeadSHA: "a4", MergeSHA: "b4"}, // GitHub's trial merge
	} {
		pr.Repo, pr.Branch, pr.Number = "acme/portal", "hero/DEMO-1", i+1
		record.SetPR(&pr)
	}
	other := bson.NewObjectID() // GitHub never named this task
	ids := []bson.ObjectID{record.TaskID, other}
	store := deliverymocks.NewStorage(t)
	store.EXPECT().ByTasks(t.Context(), ids).Return([]deliverymodel.Delivery{record}, nil)

	got, err := taskPRs{deliveries(t, store)}.PRStates(t.Context(), ids)
	require.NoError(t, err)
	require.Equal(t, []proto.MergedBranch{{Repo: "acme/portal", Branch: "hero/DEMO-1", Head: "a1", Commit: "b1"}}, got[record.TaskID].Merged)
	require.False(t, got[record.TaskID].Closed)
	require.Empty(t, got[other])
}

func TestTaskPRState_Closed(t *testing.T) {
	pr := func(states ...string) *deliverymodel.Delivery {
		d := &deliverymodel.Delivery{}
		for i, s := range states {
			d.SetPR(&deliverymodel.PR{Repo: "acme/portal", Number: i + 1, State: s})
		}
		return d
	}
	require.True(t, taskPRState(pr(deliverymodel.PRClosed, deliverymodel.PRClosed)).Closed)
	require.False(t, taskPRState(pr()).Closed)
	require.False(t, taskPRState(pr(deliverymodel.PRClosed, "open")).Closed)
	require.False(t, taskPRState(pr(deliverymodel.PRClosed, deliverymodel.PRMerged)).Closed, "merged, though its commits are not known")
}
