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
	"iamhero.dev/pkg/tenant"
)

// The hub decides a set-aside verdict without filing: it says that it is to be filed, and
// only File, which the workflow calls for the stored verdict, files it, once per call.
func TestDecides_FilesNothing(t *testing.T) {
	ctx := tenant.Set(t.Context(), "alice")
	comments, _ := talk(t)
	files, filed := filing(t)
	w := Stands{&okStands{Tasks: reviewedTask(t), Comments: comments, Deliveries: deliverymocks.NewHolders(t), FollowUps: files}}
	r := &reaction.Record{TenantID: "alice", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", SHA: "e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5", ForRelease: true}
	rv := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine", FollowUps: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, What: "missing retry test"}}}

	file, err := w.Decides(ctx, r, rv)
	require.NoError(t, err)
	assert.True(t, file, "a release review has follow-ups to file")
	assert.Empty(t, *filed)
	assert.Empty(t, rv.FollowUpTask)
	assert.True(t, rv.Foreign)

	require.NoError(t, w.File(ctx, r, rv))
	assert.Len(t, *filed, 1)
	files.AssertNumberOfCalls(t, "FileVerdict", 1)
	assert.Equal(t, "DEMO-2", rv.FollowUpTask)
}
