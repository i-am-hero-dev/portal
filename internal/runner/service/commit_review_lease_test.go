package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// queuedReview is a run store with one queued review of a commit.
type queuedReview struct {
	store  *mocks.RunStorage
	q      *model.Run
	leased bool
}

func newQueuedReview(t *testing.T, q *model.Run) *queuedReview {
	t.Helper()
	s := &queuedReview{store: mocks.NewRunStorage(t), q: q}
	e := s.store.EXPECT()
	e.OldestQueued(mock.Anything, "alice", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, string, bson.ObjectID, []string, []string, bool, bool, ...bson.ObjectID) (*model.Run, error) {
			if s.leased {
				return nil, runner.ErrRunNotFound
			}
			return s.q, nil
		}).Maybe()
	e.LoginLimit(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe() // no login is at its limit
	e.Lease(mock.Anything, "alice", q.ID, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, _, by bson.ObjectID, _ string, _ int, _ time.Time) (*model.Run, error) {
			s.leased = true
			r := *s.q
			r.RunnerID, r.LeaseEpoch, r.State = &by, 1, model.RunPreparing
			return &r, nil
		}).Maybe()
	return s
}

// editingTasks gives the task, and edits its description once between the read of
// the task and the read of its history; or fails the read of the task.
type editingTasks struct {
	t       *taskmodel.Task
	changes []*taskmodel.DescriptionChange
	edit    *taskmodel.DescriptionChange
	fail    error
	// againErr fails every read after the first: the read again after the history.
	againErr error
	reads    int
	// onReread is saved, with its history entry, right before each read after the first.
	onReread []*taskmodel.DescriptionChange
	// unrecorded: those edits get no history entry, as when storing it failed.
	unrecorded bool
	histErr    error // of every read of the history
	histories  int   // how often it was read
}

// lookup is the task store that the run service gets: it reads tasks and their history.
func (e *editingTasks) lookup(t *testing.T) Tasks {
	t.Helper()
	m := historyMocks{svcmocks.NewTasks(t), svcmocks.NewDescriptionReader(t)}
	m.Tasks.EXPECT().GetByID(mock.Anything, e.t.ID.Hex()).RunAndReturn(e.read).Maybe()
	m.DescriptionReader.EXPECT().DescriptionHistory(mock.Anything, e.t.ID.Hex()).RunAndReturn(e.history).Maybe()
	return m
}

func (e *editingTasks) read(context.Context, string) (*taskmodel.Task, error) {
	if e.fail != nil {
		return nil, e.fail
	}
	if e.reads++; e.reads > 1 && e.againErr != nil {
		return nil, e.againErr
	}
	if e.reads > 1 && len(e.onReread) > 0 {
		e.t.Description = e.onReread[0].Current
		if !e.unrecorded {
			e.changes = append(e.changes, e.onReread[0])
		}
		e.onReread = e.onReread[1:]
	}
	t := *e.t
	return &t, nil
}

func (e *editingTasks) history(context.Context, string) ([]*taskmodel.DescriptionChange, error) {
	if e.histories++; e.histErr != nil {
		return nil, e.histErr
	}
	if e.edit != nil {
		e.t.Description = e.edit.Current
		e.changes, e.edit = append(e.changes, e.edit), nil
	}
	return e.changes, nil
}

func leaseReview(t *testing.T, tasks *editingTasks, job *model.CommitReview) (*model.Run, error, *queuedReview) {
	t.Helper()
	store := newQueuedReview(t, &model.Run{
		ID: bson.NewObjectID(), TenantID: "alice", TaskID: tasks.t.ID, TaskKey: tasks.t.Key, TaskData: "old text",
		Mode: model.ModeAuto, Pipeline: model.CodexPipeline, State: model.RunQueued, CommitReview: job, ReviewTasks: []string{tasks.t.Key},
	})
	s, err := NewRuns(RunConfig{Runs: store.store, Tasks: tasks.lookup(t), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	r, err := s.Lease(context.Background(), &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}, 0, false)
	return r, err, store
}

// The runner that takes a review from the queue gets the task as it is then: the
// description in force, a notice of its edit, and a scenario taken out meanwhile.
func TestLease_ACommitReviewGetsTheTextInForce(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	task := &taskmodel.Task{
		ID: bson.NewObjectID(), Key: "DEMO-1", Description: "new text", Scenarios: []taskmodel.Scenario{{ID: "S1", Text: "kept"}},
		ScenarioHistory: []taskmodel.ScenarioChange{{ID: "S3", Action: taskmodel.ScenarioRemoved, Before: "the step on production", By: "an agent", At: start.Add(time.Minute)}},
	}
	tasks := &editingTasks{t: task, changes: []*taskmodel.DescriptionChange{{ChangedAt: start.Add(2 * time.Minute), Current: "new text"}}}
	r, err, _ := leaseReview(t, tasks, back(start))
	require.NoError(t, err)
	assert.Contains(t, r.TaskData, "new text")
	assert.Contains(t, r.TaskData, "was edited after the start")
	assert.Contains(t, r.TaskData, "Scenario S3 was taken out of the task", "a removal after the start is named")
	assert.NotContains(t, r.TaskData, "old text")
}

// An edit between the read of the task and the read of its history: the task is read
// again, so the notice never stands above the text before that edit.
func TestLease_AnEditBetweenTheTwoReads(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "text of before"}
	tasks := &editingTasks{t: task, edit: &taskmodel.DescriptionChange{ChangedAt: utc.Now(), Current: "text of now"}}
	r, err, _ := leaseReview(t, tasks, back(start))
	require.NoError(t, err)
	assert.Contains(t, r.TaskData, "was edited after the start")
	assert.Contains(t, r.TaskData, "text of now")
	assert.NotContains(t, r.TaskData, "text of before")
}

// A failed read of the task leaves the review in the queue.
func TestLease_ATaskThatCannotBeReadStaysQueued(t *testing.T) {
	t.Parallel()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	r, err, store := leaseReview(t, &editingTasks{t: task, fail: errors.New("down")}, back(utc.Now()))
	require.Error(t, err)
	assert.Nil(t, r)
	assert.False(t, store.leased)
}

// The history shows an edit that the first read has not, and the read again fails: the
// review stays in the queue, and a relaunch fails, instead of a notice above the old text.
func TestLease_TheReadAgainFails(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	edited := func() *editingTasks {
		task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "text A"}
		return &editingTasks{t: task, edit: &taskmodel.DescriptionChange{ChangedAt: utc.Now(), Current: "text B"}, againErr: errors.New("down")}
	}
	t.Run("lease", func(t *testing.T) {
		t.Parallel()
		r, err, store := leaseReview(t, edited(), back(start))
		require.Error(t, err)
		assert.Nil(t, r)
		assert.False(t, store.leased, "still queued")
	})
	t.Run("relaunch", func(t *testing.T) {
		t.Parallel()
		tasks := edited()
		machine := bson.NewObjectID()
		run := &model.Run{
			ID: bson.NewObjectID(), TaskID: tasks.t.ID, TaskData: "old text", RunnerID: &machine, LeaseEpoch: 1,
			State: model.RunRunning, Pipeline: model.SessionPipeline, KeeperIssue: model.KeeperLost, CommitReview: back(start),
		}
		s, err := NewRuns(RunConfig{Runs: hasRun(t, run), Tasks: tasks.lookup(t), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
		require.NoError(t, err)
		got, err := s.Relaunch(proto.WithLeaseEpoch(context.Background(), 1), &model.Runner{ID: machine}, run.ID.Hex())
		require.Error(t, err)
		assert.Nil(t, got)
	})
}

// Another edit is saved between the read of the history and the read again of the task:
// the notice names the time of the text that the brief has, in the lease and the relaunch.
func TestLease_AnotherEditBeforeTheReadAgain(t *testing.T) {
	t.Parallel()
	start := utc.Now().Add(-time.Hour)
	bAt, cAt := utc.Now().Add(-30*time.Minute), utc.Now().Add(-10*time.Minute)
	edited := func(more int) *editingTasks {
		task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Description: "text A"}
		e := &editingTasks{t: task, edit: &taskmodel.DescriptionChange{ChangedAt: bAt, Current: "text B"}}
		for i := 0; i < more; i++ {
			e.onReread = append(e.onReread, &taskmodel.DescriptionChange{ChangedAt: cAt.Add(time.Duration(i) * time.Minute), Current: fmt.Sprintf("text C%d", i)})
		}
		return e
	}
	relaunch := func(t *testing.T, tasks *editingTasks) *model.Run { return relaunchReview(t, tasks, start) }
	for name, get := range map[string]func(t *testing.T, tasks *editingTasks) *model.Run{
		"lease": func(t *testing.T, tasks *editingTasks) *model.Run {
			r, err, _ := leaseReview(t, tasks, back(start))
			require.NoError(t, err)
			return r
		},
		"relaunch": relaunch,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := get(t, edited(1))
			assert.Contains(t, r.TaskData, "text C0")
			assert.Contains(t, r.TaskData, cAt.UTC().Format(time.RFC3339), "the time of the text in the brief")
			assert.NotContains(t, r.TaskData, bAt.UTC().Format(time.RFC3339))
		})
		t.Run(name+", an edit without its history entry", func(t *testing.T) {
			t.Parallel()
			tasks := edited(5)
			tasks.unrecorded = true
			r := get(t, tasks)
			assert.Contains(t, r.TaskData, "but when is not known")
			assert.Equal(t, descriptionTries, tasks.reads, "bounded")
			assert.NotContains(t, r.TaskData, bAt.UTC().Format(time.RFC3339))
		})
	}
}
