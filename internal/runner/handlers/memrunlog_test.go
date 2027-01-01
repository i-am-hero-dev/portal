package handlers_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// newRunLogStore keeps the tail of each run's output behind a mock of the log
// storage. The cut to model.LogKeepRunes is tested on the real storage.
func newRunLogStore(t *testing.T) *mocks.RunLogStorage {
	t.Helper()
	var mu sync.Mutex
	logs := map[bson.ObjectID]model.RunLog{}
	s := mocks.NewRunLogStorage(t)
	s.EXPECT().Append(anything, anything, anything, anything, anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, runID, taskID bson.ObjectID, text string, replace bool, now time.Time) error {
			mu.Lock()
			defer mu.Unlock()
			l := logs[runID]
			if replace {
				l.Text = ""
			}
			l.ID, l.TenantID, l.TaskID, l.Text, l.UpdatedAt = runID, tenantID, taskID, l.Text+text, now
			logs[runID] = l
			return nil
		}).Maybe()
	s.EXPECT().Get(anything, anything, anything).RunAndReturn(
		func(_ context.Context, tenantID string, runID bson.ObjectID) (*model.RunLog, error) {
			mu.Lock()
			defer mu.Unlock()
			if l, ok := logs[runID]; ok && l.TenantID == tenantID {
				return &l, nil
			}
			return nil, runner.ErrNoRunLog
		}).Maybe()
	return s
}
