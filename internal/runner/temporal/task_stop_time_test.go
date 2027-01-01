package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// A run stopped by an older version has no stop time: it gets the full limit
// from the first check on.
func TestTaskStopWithoutATime(t *testing.T) {
	beat := utc.Now()
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "demo", KeeperSession: true, State: model.RunRunning, LastBeatAt: &beat, TaskStop: true}
	var set bson.D
	store := servingRun(t, r)
	store.EXPECT().Set(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _ string, _ bson.ObjectID, fields bson.D) { set = fields }).Return(nil)
	a := NewActivities(store, nil)
	a.timeFn = func() time.Time { return beat }
	require.False(t, runCheck(t, a, r, nil).Over)
	require.Equal(t, bson.D{{Key: model.TaskStopAtField, Value: beat}}, set)
}
