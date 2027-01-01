package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A revert to an earlier text: its own entry gives the time; without it the time is
// not known, never that of the edit away from it.
func TestLease_ARevert(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	bAt, backAt := utc.Now().Add(-30*time.Minute), utc.Now().Add(-10*time.Minute)
	for name, tc := range map[string]struct {
		changes []*taskmodel.DescriptionChange
		want    string
	}{
		"its entry is stored":             {changes: []*taskmodel.DescriptionChange{{ChangedAt: bAt, Current: "text B"}, {ChangedAt: backAt, Current: "text A"}}, want: backAt.UTC().Format(time.RFC3339)},
		"its entry was lost":              {changes: []*taskmodel.DescriptionChange{{ChangedAt: bAt, Current: "text B"}}, want: "but when is not known"},
		"lost, and all before the review": {changes: []*taskmodel.DescriptionChange{{ChangedAt: start.Add(-time.Hour), Current: "text B"}}, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tasks := &editingTasks{t: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "text A"}, changes: tc.changes}
			for path, get := range map[string]func() *model.Run{
				"lease": func() *model.Run {
					r, err, _ := leaseReview(t, tasks, back(start))
					require.NoError(t, err)
					return r
				},
				"relaunch": func() *model.Run { return relaunchReview(t, tasks, start) },
			} {
				tasks.reads = 0
				r := get()
				if tc.want == "" {
					assert.NotContains(t, r.TaskData, "edited", path)
				} else {
					assert.Contains(t, r.TaskData, tc.want, path)
				}
				assert.NotContains(t, r.TaskData, bAt.UTC().Format(time.RFC3339), path)
			}
		})
	}
}

// relaunchReview relaunches a commit review of the back that started at start.
func relaunchReview(t *testing.T, tasks *editingTasks, start time.Time) *model.Run {
	t.Helper()
	return relaunchJob(t, tasks, back(start))
}

func relaunchJob(t *testing.T, tasks *editingTasks, job *model.CommitReview) *model.Run {
	t.Helper()
	machine := bson.NewObjectID()
	run := &model.Run{
		ID: bson.NewObjectID(), TaskID: tasks.t.ID, TaskData: "old text", RunnerID: &machine, LeaseEpoch: 1,
		State: model.RunRunning, Pipeline: model.SessionPipeline, KeeperIssue: model.KeeperLost, CommitReview: job,
	}
	s, err := NewRuns(RunConfig{Runs: hasRun(t, run), Tasks: tasks.lookup(t), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	got, err := s.Relaunch(proto.WithLeaseEpoch(context.Background(), 1), &model.Runner{ID: machine}, run.ID.Hex())
	require.NoError(t, err)
	return got
}
