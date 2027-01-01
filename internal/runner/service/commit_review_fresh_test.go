package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// historyMocks is a task store that also has the history of its descriptions.
type historyMocks struct {
	*svcmocks.Tasks
	*svcmocks.DescriptionReader
}

// historyTask is such a store with one task.
func historyTask(t *testing.T, task *taskmodel.Task, changes []*taskmodel.DescriptionChange, err error) historyMocks {
	t.Helper()
	m := historyMocks{givenTasks(t, task), svcmocks.NewDescriptionReader(t)}
	m.DescriptionReader.EXPECT().DescriptionHistory(mock.Anything, task.ID.Hex()).Return(changes, err).Maybe()
	return m
}

const decided = "Decided by the owner\nNo answers or comments.\n"

// A review that waited gets the description in force, and a notice when it was edited
// after the start of the review that gave the back. Only the history counts.
func TestFreshCommitReview_TheTextInForce(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	edit := func(at time.Time) []*taskmodel.DescriptionChange {
		return []*taskmodel.DescriptionChange{{ChangedAt: at, Current: "new text"}}
	}
	for name, tc := range map[string]struct {
		job     *model.CommitReview
		changes []*taskmodel.DescriptionChange
		err     error
		notice  string // "" = none
		stored  bool   // the text stays as stored
	}{
		"edited after the back":     {job: back(start), changes: edit(start.Add(30 * time.Minute)), notice: start.Add(30 * time.Minute).UTC().Format(time.RFC3339)},
		"two edits, the newest":     {job: back(start), changes: append(edit(start.Add(time.Minute)), edit(start.Add(40*time.Minute))...), notice: start.Add(40 * time.Minute).UTC().Format(time.RFC3339)},
		"an edit during the review": {job: back(start), changes: edit(start.Add(time.Second)), notice: "was edited after the start"},
		"the same millisecond":      {job: back(start), changes: edit(start)},
		"only an older edit":        {job: back(start), changes: edit(start.Add(-time.Minute))},
		"no edit at all":            {job: back(start)},
		"history unreadable":        {job: back(start), err: errors.New("down"), notice: "It is not known whether"},
		"a first review":            {job: &model.CommitReview{Fresh: true, Context: decided, Tail: descriptionLine}, changes: edit(start.Add(time.Minute))},
		"a run of before":           {job: &model.CommitReview{BackAt: start}, changes: edit(start.Add(time.Minute)), stored: true},
		"a decision":                {job: &model.CommitReview{Fresh: true, Decision: bson.NewObjectID()}, stored: true},
		"a reading":                 {job: &model.CommitReview{Fresh: true, Reading: bson.NewObjectID()}, stored: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "new text"}
			s := &Runs{cfg: RunConfig{Tasks: historyTask(t, task, tc.changes, tc.err), Log: zap.NewNop()}}
			r := &model.Run{TaskData: "old text", CommitReview: tc.job}
			data, fresh, err := s.freshCommitReview(context.Background(), r, task)
			require.NoError(t, err)
			if fresh {
				r.TaskData = data
			}
			if tc.stored {
				assert.Equal(t, "old text", r.TaskData)
				return
			}
			assert.Contains(t, r.TaskData, "new text")
			assert.NotContains(t, r.TaskData, "old text")
			if tc.notice == "" {
				assert.Equal(t, tc.job.Context+tc.job.Tail+taskText(task), r.TaskData, "no notice: as at the start")
				return
			}
			assert.Contains(t, r.TaskData, tc.notice)
			hub, own, found := cutAt(r.TaskData, descriptionLine)
			require.True(t, found)
			assert.Contains(t, hub, tc.notice, "the notice is the hub's, above the description")
			assert.Equal(t, taskText(task), own)
		})
	}
}

// A relaunch of a review that waited reads the task again too.
func TestRelaunch_ACommitReviewGetsTheTextInForce(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "new text"}
	machine := bson.NewObjectID()
	run := &model.Run{
		ID: bson.NewObjectID(), TaskID: task.ID, TaskData: "old text", RunnerID: &machine, LeaseEpoch: 1,
		State: model.RunRunning, Pipeline: model.SessionPipeline, KeeperIssue: model.KeeperLost, CommitReview: back(start),
	}
	tasks := historyTask(t, task, []*taskmodel.DescriptionChange{{ChangedAt: start.Add(time.Minute), Current: "new text"}}, nil)
	s, err := NewRuns(RunConfig{Runs: hasRun(t, run), Tasks: tasks, Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	got, err := s.Relaunch(proto.WithLeaseEpoch(context.Background(), 1), &model.Runner{ID: machine}, run.ID.Hex())
	require.NoError(t, err)
	assert.Contains(t, got.TaskData, "new text")
	assert.Contains(t, got.TaskData, "was edited after the start")
}

// The back starts at its review's start, or at its verdict when none was stored.
func TestBackAt_FallsBackToTheVerdict(t *testing.T) {
	t.Parallel()
	started, said := utc.Now().Add(-2*time.Hour), utc.Now().Add(-time.Hour)
	for name, tc := range map[string]struct {
		start time.Time
		want  time.Time
	}{"stored start": {started, started}, "no start": {time.Time{}, said}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := &taskmodel.Comment{AuthorName: "Codex", CreatedAt: said, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: "abcdef1", StartedAt: tc.start}}
			assert.Equal(t, tc.want, backAt([]*taskmodel.Comment{c}))
		})
	}
}

func back(since time.Time) *model.CommitReview {
	return &model.CommitReview{Fresh: true, Context: decided, Tail: descriptionLine, BackAt: since}
}

func cutAt(s, sep string) (before, after string, found bool) {
	for i := len(s) - len(sep); i >= 0; i-- {
		if s[i:i+len(sep)] == sep {
			return s[:i], s[i+len(sep):], true
		}
	}
	return s, "", false
}
