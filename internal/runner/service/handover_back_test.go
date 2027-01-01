package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// A run that made no commit on a backed head ends with the reason and hands nothing over.
func TestHandover_ARunThatFixedNothingEnds(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	r := &model.Run{TenantID: "alice", ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), RunnerID: &rn.ID, State: model.RunRunning, Mode: model.ModeAuto}
	store, status, reports := runnermocks.NewRunStorage(t), svcmocks.NewTaskStatus(t), svcmocks.NewReports(t)
	tokens := struct {
		*svcmocks.RunTokens
		*svcmocks.RunTokenLister
	}{svcmocks.NewRunTokens(t), svcmocks.NewRunTokenLister(t)}
	tokens.RunTokenLister.EXPECT().RunTokenIDs(mock.Anything, "alice", r.ID.Hex()).Return([]string{"own"}, nil)
	reports.EXPECT().ListByTask(mock.Anything, r.TaskID.Hex()).Return([]*taskmodel.Comment{
		{AuthorID: "own", Report: &taskmodel.Report{State: taskmodel.ReportWorking}},
	}, nil)
	store.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil).Once()
	status.EXPECT().Update(mock.Anything, r.TaskID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool { return in.NoCommits && in.HandOverChecked })).
		Return(nil, &task.BackNotFixedError{SHA: "aaaaaaa1"}).Once()
	store.EXPECT().UpdateByRunner(mock.Anything, "alice", r.ID, rn.ID, mock.MatchedBy(func(set bson.D) bool {
		why, _ := set[0].Value.(string)
		return set[0].Key == reasonField && assert.Contains(t, why, "push the fix first")
	})).Return(r, nil).Once()
	s := &Runs{cfg: RunConfig{Runs: store, Tasks: givenTasks(t, &taskmodel.Task{})}, tokens: tokens, reports: reports, status: status}
	require.NoError(t, s.Handover(t.Context(), rn, r.ID.Hex(), true))
}
