package tierlabel_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/internal/tierlabel/mocks"
)

// The repair of a lost trigger, whatever auto-merge of the project says: every record with a
// pull request that is not merged is looked at, also one that iamhero only opened.
func TestSweep_AsksForEveryTaskEvenAfterOneFails(t *testing.T) {
	// fixed ids and a fixed time: none of them is in its slot of the day
	first, second, merged, old := bson.ObjectID{1}, bson.ObjectID{2}, bson.ObjectID{3}, bson.ObjectID{4}
	records, looks := mocks.NewRecords(t), deliverymocks.NewLabelLooks(t)
	records.EXPECT().LabelTargets(mock.Anything).Return([]model.Delivery{
		{TenantID: "alice", TaskID: first, TaskKey: "DEMO-1", PRs: []model.PR{{Number: 1, State: model.PROpen, Branch: "hero/DEMO-1"}}},
		{TenantID: "bob", TaskID: second, TaskKey: "DEMO-2", Opened: []model.OpenedPR{{Repo: "acme/portal", Number: 2}}},
		{TenantID: "alice", TaskID: merged, TaskKey: "DEMO-3", PRs: []model.PR{{Repo: "acme/portal", Number: 3, State: model.PRMerged, Branch: "hero/DEMO-3"}}, Opened: []model.OpenedPR{{Repo: "acme/portal", Number: 3}}},
		{TenantID: "alice", TaskID: old, TaskKey: "DEMO-4", PRs: []model.PR{{Number: 4, State: model.PRClosed, Branch: "hero/DEMO-4"}}},
	}, nil)
	looks.EXPECT().Look(mock.Anything, "alice", first).Return(errors.New("no answer"))
	looks.EXPECT().Look(mock.Anything, "bob", second).Return(nil)

	tasks := mocks.NewTasks(t)
	tasks.EXPECT().FindByID(mock.Anything, second).Return(&taskmodel.Task{Status: taskmodel.StatusReview}, nil)
	tasks.EXPECT().FindByID(mock.Anything, old).Return(&taskmodel.Task{Status: taskmodel.StatusDone}, nil)
	s := &tierlabel.Sweep{Records: records, Tasks: tasks, Looks: looks, Now: func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }}
	require.ErrorContains(t, s.Run(context.Background()), "no answer")
}
