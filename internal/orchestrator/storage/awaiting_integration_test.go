//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// The tests are asked about the heads that have no ok, not about the task as a whole.
func TestCriticalOpen_TheHeadsThatAwaitAnOK(t *testing.T) {
	r := newHand(t)
	k := r.critical(taskmodel.StatusReview, nil)
	other := strings.Repeat("c", 40)
	open := func(n int, sha string) bson.M {
		return bson.M{"repo": "acme/app", "number": n, "state": "open", "base": "", "headSHA": sha, "branch": "hero/" + k.Key, "at": r.now}
	}
	r.insert("task_deliveries", bson.M{"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": bson.A{open(6, handSHA), open(7, other)}})
	var asked []string
	r.events.WithTests(func(_ context.Context, _ *taskmodel.Task, awaiting []string) (bool, error) {
		asked = awaiting
		return false, nil
	})
	assert.True(t, r.criticalOpen())
	assert.Equal(t, []string{handSHA, other}, asked)
	r.says(k, taskmodel.ReviewOK, r.now.Add(-time.Minute))
	assert.True(t, r.criticalOpen())
	assert.Equal(t, []string{other}, asked)
}
