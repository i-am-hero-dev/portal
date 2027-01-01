//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type rails struct {
	*fixture
	trains *testtrain.Plans
	plan   *testtrain.Planner
	board  *testtrain.Board
	db     *mg.Session
	report time.Time // of the last hand-over
	asked  int       // how often the board had a hand-over planned
	named  bool      // a repo of the project names tests
	// machine is the only one of the owner; nil: one that takes jobs answers.
	machine func() *model.Runner
}

func setupRails(t *testing.T) *rails {
	t.Helper()
	ses := dockermongo.OwnDatabase(t)
	jobs, trains := testtrain.NewStore(ses), testtrain.NewPlans(ses)
	ctx := tenant.Set(t.Context(), "acme")
	require.NoError(t, jobs.EnsureIndexes(ctx))
	require.NoError(t, trains.EnsureIndexes(ctx))
	r := &rails{
		fixture: &fixture{&testtrain.Service{On: true, Store: jobs, Every: 5 * time.Millisecond}, ctx}, trains: trains, db: ses,
		plan:  &testtrain.Planner{Source: source(t), Jobs: jobs, Trains: trains, Watch: watched},
		board: &testtrain.Board{On: true, Trains: trains, Jobs: jobs},
	}
	r.board.Named = func(context.Context, string, bson.ObjectID) (bool, error) { return r.named, nil }
	r.board.HandedOver = func(context.Context, bson.ObjectID) (time.Time, error) { return r.report, nil }
	r.board.Ask = func(context.Context, bson.ObjectID) error { r.asked++; return nil }
	return r
}

func (r *rails) handOver(t *testing.T, task bson.ObjectID, sha string) {
	t.Helper()
	turn, err := r.plan.Begin(r.ctx, "acme", task)
	require.NoError(t, err)
	require.NoError(t, r.try(task, sha, turn))
	require.NoError(t, r.plan.Settle(r.ctx, "acme", task, 0, turn))
}

// try is a plan with the turn that was taken before.
func (r *rails) try(task bson.ObjectID, sha string, turn int64) error {
	_, err := r.plan.Plan(r.ctx, &testtrain.Asked{
		TenantID: "acme", TaskID: task, Turn: turn, Person: "alice", HandOver: bson.NewObjectID(),
		Heads: []testtrain.Head{{Repo: "acme/shop", SHA: sha, Commits: []string{sha}}},
	})
	return err
}

func (r *rails) job(t *testing.T, sha string) *testtrain.Job {
	t.Helper()
	js, err := r.Store.Of(r.ctx, "acme", "acme/shop", sha)
	require.NoError(t, err)
	if len(js) == 0 {
		return nil
	}
	return &js[len(js)-1] // the last run
}

func TestMongo_BackToAnEarlierCommit(t *testing.T) {
	r, task := setupRails(t), bson.NewObjectID()
	r.handOver(t, task, first)
	r.handOver(t, task, second)
	assert.Nil(t, r.job(t, first))
	r.handOver(t, task, first)
	require.NotNil(t, r.job(t, first))
	assert.Equal(t, testtrain.Waiting, r.job(t, first).State)
	assert.Nil(t, r.job(t, second))
	p, err := r.trains.Of(r.ctx, "acme", task)
	require.NoError(t, err)
	require.Len(t, p.Trains, 2, "one per commit")
	for _, tr := range p.Trains {
		assert.Equal(t, tr.SHA == second, tr.Stale)
	}
	standing, err := r.board.OfTask(r.ctx, task)
	require.NoError(t, err)
	require.Len(t, standing, 1)
	assert.Equal(t, first, standing[0].SHA)
	assert.Equal(t, "browser", testtrain.OpenKinds(standing, first))
	assert.Empty(t, testtrain.OpenKinds(standing, second))
}

func TestMongo_ATakenJobIsNotDropped(t *testing.T) {
	r, task, rn := setupRails(t), bson.NewObjectID(), machine("alice")
	r.handOver(t, task, first)
	waits := r.job(t, first)
	taken := r.take(t, rn)
	require.NotNil(t, taken)
	require.NoError(t, r.Store.GiveUp(r.ctx, waits, "nobody", utc.Now()))
	sameLease(t, r.fixture, taken)
	r.handOver(t, task, second)
	j := r.job(t, first)
	require.NotNil(t, j)
	assert.Equal(t, testtrain.Running, j.State)
	assert.Zero(t, j.Run)
}

func TestMongo_ASharedJobStays(t *testing.T) {
	r, one, other := setupRails(t), bson.NewObjectID(), bson.NewObjectID()
	r.handOver(t, one, first)
	r.handOver(t, other, first)
	waiting, err := r.trains.Waiting(r.ctx, r.job(t, first))
	require.NoError(t, err)
	assert.Len(t, waiting, 2)
	r.handOver(t, one, second)
	require.NotNil(t, r.job(t, first))
	assert.Equal(t, []bson.ObjectID{other}, r.job(t, first).TaskIDs)
	waiting, err = r.trains.Waiting(r.ctx, r.job(t, first))
	require.NoError(t, err)
	require.Len(t, waiting, 1)
	assert.Equal(t, other, waiting[0].TaskID)
}

func TestMongo_AFailedJobRunsAgain(t *testing.T) {
	r, task, rn := setupRails(t), bson.NewObjectID(), machine("alice")
	var told []string
	r.Ended = ended(&told)
	r.handOver(t, task, first)
	j, one := r.take(t, rn), 1
	require.NoError(t, r.Report(r.ctx, rn, j.ID.Hex(), &testtrain.Report{Lease: j.Lease, State: testtrain.Running}))
	assert.Empty(t, told)
	require.NoError(t, r.Report(r.ctx, rn, j.ID.Hex(), &testtrain.Report{Lease: j.Lease, State: testtrain.Failed, ExitCode: &one, Log: "--- FAIL"}))
	assert.Equal(t, []string{testtrain.Failed}, told)

	r.handOver(t, task, first)
	got := r.job(t, first)
	assert.Equal(t, testtrain.Waiting, got.State)
	assert.Equal(t, 1, got.Run)
	assert.NotEqual(t, j.ID, got.ID)
	require.ErrorIs(t, r.Report(r.ctx, rn, j.ID.Hex(), &testtrain.Report{Lease: j.Lease, State: testtrain.Failed, ExitCode: &one}), testtrain.ErrNotYours, "the first try, late")
	again := r.take(t, rn)
	require.NotNil(t, again)
	r.pass(t, rn, again)
	r.handOver(t, task, first)
	assert.Equal(t, testtrain.Passed, r.job(t, first).State, "what passed does not run again")
}

// The machine of another person took the shared job and died, and that person's task went on.
func TestMongo_ASharedJobOfASilentMachine(t *testing.T) {
	r, hers, his := setupRails(t), bson.NewObjectID(), bson.NewObjectID()
	r.handOver(t, hers, first)
	require.NotNil(t, r.take(t, machine("alice")))
	tr := &testtrain.Train{TenantID: "acme", OwnerID: "bob", TaskID: his, Repo: "acme/shop", SHA: first}
	require.NoError(t, r.Store.Silent(r.ctx, tr, utc.Now()))
	assert.Equal(t, testtrain.Running, r.job(t, first).State, "it answers")
	require.NoError(t, r.Store.Silent(r.ctx, tr, utc.Now().Add(testtrain.Silence+time.Second)))
	assert.Equal(t, testtrain.Waiting, r.job(t, first).State)
}

func TestMongo_ADeletedJobDoesNotWait(t *testing.T) {
	r, task := setupRails(t), bson.NewObjectID()
	r.handOver(t, task, first)
	for _, c := range []struct {
		name string
		do   func() error
		open int
	}{
		{"its job is on its way", func() error {
			_, err := r.db.Collection("test_jobs").DeleteMany(r.ctx, bson.D{})
			return err
		}, 1},
		{"it was deleted after 30 days", func() error {
			_, err := r.db.Collection("test_plans").UpdateMany(r.ctx, bson.D{}, bson.D{{Key: "$set", Value: bson.D{{Key: "trains.0.askedAt", Value: utc.Now().Add(-31 * 24 * time.Hour)}}}})
			return err
		}, 0},
	} {
		require.NoError(t, c.do())
		all, err := r.board.OfTask(r.ctx, task)
		require.NoError(t, err)
		assert.Len(t, all, c.open, c.name)
	}
}
