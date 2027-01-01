//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/utc"
)

// current are the commits that count for the task.
func (r *rails) current(t *testing.T, task bson.ObjectID) (out []string) {
	t.Helper()
	p, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	for i := range p.Trains {
		if tr := &p.Trains[i]; !tr.Stale {
			out = append(out, tr.SHA)
		}
	}
	return out
}

func (r *rails) begin(t *testing.T, task bson.ObjectID) int64 {
	t.Helper()
	turn, err := r.plan.Begin(r.ctx, "acme", task)
	require.NoError(t, err)
	return turn
}

// Both plans know the first commit only. Whatever they write, and when, the one that began
// last counts alone, and no job of the other waits.
func TestMongo_TwoPlansAtOnce(t *testing.T) {
	r := setupRails(t)
	for name, order := range map[string]func(task bson.ObjectID, older, newer int64){
		"the older one is late": func(task bson.ObjectID, older, newer int64) {
			require.NoError(t, r.try(task, third, newer))
			require.ErrorIs(t, r.try(task, second, older), testtrain.ErrReplaced)
		},
		"the older one first": func(task bson.ObjectID, older, newer int64) {
			require.ErrorIs(t, r.try(task, second, older), testtrain.ErrReplaced)
			require.NoError(t, r.try(task, third, newer))
		},
		"at the same moment": func(task bson.ObjectID, older, newer int64) {
			var wg sync.WaitGroup
			var late, last error
			wg.Go(func() { late = r.try(task, second, older) })
			wg.Go(func() { last = r.try(task, third, newer) })
			wg.Wait()
			require.ErrorIs(t, late, testtrain.ErrReplaced)
			require.NoError(t, last)
		},
	} {
		task := bson.NewObjectID()
		r.handOver(t, task, first)
		order(task, r.begin(t, task), r.begin(t, task))
		assert.Equal(t, []string{third}, r.current(t, task), name)
		n, err := r.db.Collection("test_jobs").CountDocuments(r.ctx, bson.D{{Key: "taskIDs", Value: task}, {Key: "state", Value: testtrain.Waiting}})
		require.NoError(t, err)
		assert.EqualValues(t, 1, n, name)
	}
}

// The turn is lost between the read of the plan and its write.
func TestMongo_CommitNeedsTheTurn(t *testing.T) {
	r, task := setupRails(t), bson.NewObjectID()
	older := r.begin(t, task)
	newer := r.begin(t, task)
	require.ErrorIs(t, r.trains.Commit(r.ctx, "acme", task, older, []testtrain.Train{{SHA: first}}), testtrain.ErrReplaced)
	require.NoError(t, r.trains.Commit(r.ctx, "acme", task, newer, []testtrain.Train{{SHA: second}}))
	require.ErrorIs(t, r.trains.Commit(r.ctx, "other", task, newer, nil), testtrain.ErrReplaced)
	assert.Equal(t, []string{second}, r.current(t, task))

	stored, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	require.ErrorIs(t, r.trains.Commit(r.ctx, "acme", task, older, []testtrain.Train{{SHA: third}}), testtrain.ErrReplaced)
	after, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	assert.Equal(t, stored.Gen, after.Gen)
	assert.Equal(t, stored.Trains, after.Trains)
}

func (r *rails) looker(t *testing.T, d *deskOf, p *testtrain.Plan) *testtrain.Looker {
	t.Helper()
	return &testtrain.Looker{
		On:     true,
		Trains: r.trains, Jobs: r.Store, Tasks: d.tasks(t), Link: func(j *testtrain.Job) string { return j.ID.Hex() },
		NoTaker: func(context.Context, string) (string, error) {
			if r.machine == nil {
				return "", nil
			}
			return testtrain.NoTaker([]*model.Runner{r.machine()}, utc.Now()), nil
		},
		Review:   func(context.Context, *testtrain.Train) error { return nil },
		HandOver: func(context.Context, bson.ObjectID) (bson.ObjectID, error) { return p.Trains[0].HandOver, nil },
		Tell:     func(context.Context, string, *taskmodel.Task, bson.ObjectID, string) {},
	}
}

// look looks at the current train of the task and says what it did.
func (r *rails) look(t *testing.T, task bson.ObjectID) (d *deskOf, reviewed bool) {
	t.Helper()
	p, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	require.Len(t, p.Trains, 1)
	d = &deskOf{t: &taskmodel.Task{ID: task, Key: "DEMO-1", Status: taskmodel.StatusReview}}
	l := r.looker(t, d, p)
	l.Review = func(context.Context, *testtrain.Train) error { reviewed = true; return nil }
	_, err = l.Look(r.ctx, "acme", p.Trains[0].ID)
	require.NoError(t, err)
	return d, reviewed
}

// Two tasks share a job that failed. One hands the commit over again and it passes before
// the other one looked.
func TestMongo_ARepeatLeavesTheResultToTheOther(t *testing.T) {
	r, hers, his, rn, one := setupRails(t), bson.NewObjectID(), bson.NewObjectID(), machine("alice"), 1
	r.handOver(t, hers, first)
	r.handOver(t, his, first)
	red := r.take(t, rn)
	require.NoError(t, r.Report(r.ctx, rn, red.ID.Hex(), &testtrain.Report{Lease: red.Lease, State: testtrain.Failed, ExitCode: &one, Log: "--- FAIL: TestPrice (0s)"}))
	r.handOver(t, hers, first)
	green := r.take(t, rn)
	require.NotEqual(t, red.ID, green.ID)
	r.pass(t, rn, green)

	d, reviewed := r.look(t, hers)
	assert.True(t, reviewed)
	assert.Equal(t, taskmodel.StatusReview, d.t.Status)
	d, reviewed = r.look(t, his)
	assert.False(t, reviewed)
	assert.Equal(t, taskmodel.StatusInProgress, d.t.Status)
	require.Len(t, d.comments, 1)
	assert.Contains(t, d.comments[0], "TestPrice")
	assert.Contains(t, d.comments[0], red.ID.Hex())

	old, err := r.board.Job(r.ctx, red.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, testtrain.Failed, old.State)
	assert.Contains(t, old.Log, "TestPrice")
	standing, err := r.board.OfTask(r.ctx, his)
	require.NoError(t, err)
	assert.Equal(t, "browser", testtrain.FailedKinds(standing, first))
	r.handOver(t, his, first)
	standing, err = r.board.OfTask(r.ctx, his)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Passed, standing[0].State(), "it takes the pass that is there")
}

func (r *rails) unplanned(t *testing.T, task *taskmodel.Task) bool {
	t.Helper()
	got, err := r.board.Unplanned(r.ctx, task)
	require.NoError(t, err)
	return got
}

func inReview() *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Status: taskmodel.StatusReview, StatusHistory: []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: utc.Now()}}}
}

// NotOver answers as the refusal of a review does: not over while unplanned, waiting,
// running or failed.
func TestMongo_NotOver(t *testing.T) {
	r, task, rn, one := setupRails(t), inReview(), machine("alice"), 1
	over := func() bool {
		got, err := r.board.NotOver(r.ctx, task, nil)
		require.NoError(t, err)
		return !got
	}
	assert.True(t, over(), "its repos name no tests")
	r.named = true
	assert.False(t, over(), "not planned")
	n, err := r.trains.Ask(r.ctx, "acme", task.ID, "")
	require.NoError(t, err)
	r.handOver(t, task.ID, first)
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, n, 0))
	assert.False(t, over(), "waiting")
	red := r.take(t, rn)
	assert.False(t, over(), "running")
	require.NoError(t, r.Report(r.ctx, rn, red.ID.Hex(), &testtrain.Report{Lease: red.Lease, State: testtrain.Failed, ExitCode: &one, Log: "--- FAIL: TestPrice (0s)"}))
	assert.False(t, over(), "failed")
	r.handOver(t, task.ID, first)
	for j := r.take(t, rn); j != nil; j = r.take(t, rn) {
		r.pass(t, rn, j)
	}
	assert.True(t, over(), "passed")

	// A process that asks for no plan sees a hand-over that nobody noted.
	r.board.Ask, r.report = nil, utc.Now().Add(time.Hour)
	assert.False(t, over())
}

// Nothing of the project was ever tested. The repo says whether there is something to wait for.
func TestMongo_UnplannedFromTheFirstHandOver(t *testing.T) {
	r, task := setupRails(t), inReview()
	assert.False(t, r.unplanned(t, task), "its repos name no tests")
	r.named = true
	assert.True(t, r.unplanned(t, task), "handed over, not noted yet")
	n, err := r.trains.Ask(r.ctx, "acme", task.ID, "")
	require.NoError(t, err)
	assert.True(t, r.unplanned(t, task))
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, n, 0))
	assert.False(t, r.unplanned(t, task))

	time.Sleep(2 * time.Millisecond)
	r.report = utc.Now()
	assert.True(t, r.unplanned(t, task), "handed over again without a move, not noted yet")
}

// The hand-over is long ago, and the plan of the push takes its time.
func TestMongo_UnplannedAfterAPush(t *testing.T) {
	r, task := setupRails(t), inReview()
	task.StatusHistory[0].ChangedAt = utc.Now().Add(-time.Hour)
	require.NoError(t, r.whole(task.ID, first))
	assert.False(t, r.unplanned(t, task))
	one, err := r.trains.Ask(r.ctx, "acme", task.ID, "")
	require.NoError(t, err)
	two, err := r.trains.Ask(r.ctx, "acme", task.ID, "")
	require.NoError(t, err)
	r.age(t, task.ID, 10*time.Minute)
	assert.True(t, r.unplanned(t, task))
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, one, 0))
	assert.True(t, r.unplanned(t, task), "the second push is not planned")
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, two, 0))
	require.NoError(t, r.trains.Settle(r.ctx, "acme", task.ID, one, 0))
	assert.False(t, r.unplanned(t, task))
}

// age makes the last note of the task that old.
func (r *rails) age(t *testing.T, task bson.ObjectID, d time.Duration) {
	t.Helper()
	_, err := r.db.Collection("test_plans").UpdateByID(r.ctx, task, bson.D{{Key: "$set", Value: bson.D{{Key: "askedAt", Value: utc.Now().Add(-d)}, {Key: "at", Value: utc.Now().Add(-d)}}}})
	require.NoError(t, err)
}
