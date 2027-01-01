package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// A report review goes to a runner that knows them, carries the report and no commit.
func TestCommitReviews_StartOfAReport(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	ctx := tenant.Set(t.Context(), "alice")
	in.SHA, in.Report = "", &taskmodel.Comment{ID: bson.NewObjectID(), Body: "the cause is a slow index", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}

	require.Error(t, s.Start(ctx, in), "no runner knows report reviews yet")
	assert.Nil(t, st.run)

	d.machines[1].Status.Pipelines = append(d.machines[1].Status.Pipelines, model.ReportReviews)
	st.store.EXPECT().ReportRuns(mock.Anything, in.Task.ID, in.Report.ID, mock.Anything).Return(nil, nil).Once()
	require.NoError(t, s.Start(ctx, in))
	require.NotNil(t, st.run)
	assert.Equal(t, in.Report.ID, st.run.CommitReview.Report)
	assert.Empty(t, st.run.CommitReview.SHA)
	assert.Contains(t, st.run.TaskData, "the cause is a slow index")
}
