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
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	first  = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	second = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
)

type fixture struct {
	*testtrain.Service
	ctx context.Context
}

func setup(t *testing.T) *fixture {
	t.Helper()
	s := testtrain.NewStore(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return &fixture{&testtrain.Service{On: true, Store: s, Every: 5 * time.Millisecond}, tenant.Set(context.Background(), "acme")}
}

func (f *fixture) queue(t *testing.T, sha, kind string) *testtrain.Job {
	t.Helper()
	j, err := f.Queue(f.ctx, &testtrain.Job{Repo: "acme/shop", SHA: sha, Kind: kind, Command: "make test", Limit: time.Hour, OwnerID: "alice", TaskIDs: []bson.ObjectID{bson.NewObjectID()}})
	require.NoError(t, err)
	return j
}

func machine(owner string) *model.Runner {
	return &model.Runner{ID: bson.NewObjectID(), TenantID: "acme", OwnerID: owner, Name: "mac", Status: model.Status{TestJobs: true}}
}

func (f *fixture) take(t *testing.T, rn *model.Runner) *testtrain.Job {
	t.Helper()
	j, err := f.Lease(f.ctx, rn, time.Millisecond)
	if err != nil {
		require.ErrorIs(t, err, testtrain.ErrNoJob)
		return nil
	}
	return j
}

func (f *fixture) pass(t *testing.T, rn *model.Runner, j *testtrain.Job) {
	t.Helper()
	zero := 0
	require.NoError(t, f.Report(f.ctx, rn, j.ID.Hex(), &testtrain.Report{Lease: j.Lease, State: testtrain.Passed, ExitCode: &zero, Log: "ok"}))
}

// Two jobs of one kind run one after another, also when the machine asks many times at
// once; another kind runs beside them.
func TestLease_OneJobOfAKindAtATime(t *testing.T) {
	f, rn := setup(t), machine("alice")
	one, two, unit := f.queue(t, first, "browser"), f.queue(t, second, "browser"), f.queue(t, second, "integration")
	var mu sync.Mutex
	got := map[bson.ObjectID]int{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if j, err := f.Lease(f.ctx, rn, time.Millisecond); err == nil {
				mu.Lock()
				defer mu.Unlock()
				got[j.ID]++
			}
		})
	}
	wg.Wait()
	require.Equal(t, map[bson.ObjectID]int{one.ID: 1, unit.ID: 1}, got)

	taken, err := f.Store.Get(f.ctx, "acme", one.ID)
	require.NoError(t, err)
	f.pass(t, rn, taken)
	next := f.take(t, rn)
	require.NotNil(t, next)
	assert.Equal(t, two.ID, next.ID)
	other := machine("alice")
	third := f.queue(t, first[:39]+"c", "browser")
	assert.Equal(t, third.ID, f.take(t, other).ID, "another machine has lanes of its own")
}

func TestLease_OnlyTheOwnersMachinesThatTurnedItOn(t *testing.T) {
	f := setup(t)
	f.queue(t, first, "browser")
	off, stranger, elsewhere := machine("alice"), machine("bob"), machine("alice")
	off.Status.TestJobs, elsewhere.TenantID = false, "other"
	for _, rn := range []*model.Runner{off, stranger, elsewhere} {
		assert.Nil(t, f.take(t, rn))
	}

	// A machine reads the repo of a job only while it runs that job, and only that job's.
	owns := machine("alice")
	j := f.take(t, owns)
	require.NotNil(t, j)
	got, err := f.Store.Working(f.ctx, owns, j.ID, "acme/shop")
	require.NoError(t, err)
	assert.Equal(t, j.TaskIDs[0], got)
	moved := *owns
	moved.TenantID = "other"
	for who, repo := range map[*model.Runner]string{owns: "evil/repo", machine("alice"): "acme/shop", &moved: "acme/shop"} {
		_, err = f.Store.Working(f.ctx, who, j.ID, repo)
		assert.ErrorIs(t, err, testtrain.ErrNoJob)
	}

	// Only that machine reports on it, and what it writes is read back.
	two := 2
	report := &testtrain.Report{Lease: j.Lease, State: testtrain.Failed, ExitCode: &two, Reason: "exit 2", Log: "two failed"}
	require.ErrorIs(t, f.Report(f.ctx, machine("alice"), j.ID.Hex(), report), testtrain.ErrNotYours)
	require.NoError(t, f.Report(f.ctx, owns, j.ID.Hex(), report))
	stored, err := f.Store.Get(f.ctx, "acme", j.ID)
	require.NoError(t, err)
	assert.Equal(t, []any{testtrain.Failed, &two, "exit 2", "two failed"}, []any{stored.State, stored.ExitCode, stored.Reason, stored.Log})
	assert.NotNil(t, stored.BeatAt)
	assert.NotNil(t, stored.EndedAt)
	_, err = f.Store.Working(f.ctx, owns, j.ID, "acme/shop")
	assert.ErrorIs(t, err, testtrain.ErrNoJob, "the job ended")
	report.State, report.ExitCode = testtrain.Running, nil
	require.ErrorIs(t, f.Report(f.ctx, owns, j.ID.Hex(), report), testtrain.ErrNotYours)
}

// The tests of a commit run once, for all the tasks that name it.
func TestQueue_OneJobPerCommitAndKind(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { f.queue(t, first, "browser") })
	}
	wg.Wait()
	j := f.take(t, machine("alice"))
	require.NotNil(t, j)
	assert.Len(t, j.TaskIDs, 8)
	assert.Nil(t, f.take(t, machine("alice")))
}

// sameLease: the job still runs under the grant that was given.
func sameLease(t *testing.T, f *fixture, grant *testtrain.Job) {
	t.Helper()
	got, err := f.Store.Get(f.ctx, "acme", grant.ID)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Running, got.State)
	assert.Equal(t, grant.Lease, got.Lease)
	assert.Equal(t, grant.RunnerID, got.RunnerID)
	assert.Equal(t, grant.RunnerName, got.RunnerName)
}

// A silent machine loses its job to the next one, and its late report changes nothing.
func TestTake_ASilentMachineLosesItsJob(t *testing.T) {
	f, rn, now := setup(t), machine("alice"), utc.Now()
	f.queue(t, first, "browser")
	late, err := f.Store.Take(f.ctx, rn, now)
	require.NoError(t, err)
	var last *testtrain.Job
	for i := 1; i < testtrain.MaxTries; i++ {
		now = now.Add(testtrain.Silence + time.Second)
		last, err = f.Store.Take(f.ctx, rn, now)
		require.NoError(t, err)
	}
	zero := 0
	err = f.Report(f.ctx, rn, late.ID.Hex(), &testtrain.Report{Lease: late.Lease, State: testtrain.Passed, ExitCode: &zero})
	require.ErrorIs(t, err, testtrain.ErrNotYours)
	require.Greater(t, last.Lease, late.Lease)
	sameLease(t, f, last)
	_, err = f.Store.Take(f.ctx, rn, now.Add(testtrain.Silence+time.Second))
	require.ErrorIs(t, err, testtrain.ErrNoJob)
	j, err := f.Store.Get(f.ctx, "acme", late.ID)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Broken, j.State)
	assert.NotEmpty(t, j.Reason)
}

// A runner that restarts again and again does not use up the tries.
func TestReport_AJobGivenBackIsNotATry(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(t, first, "browser")
	for range testtrain.MaxTries + 2 {
		j := f.take(t, rn)
		require.NotNil(t, j)
		require.Equal(t, 1, j.Tries)
		require.NoError(t, f.Report(f.ctx, rn, j.ID.Hex(), &testtrain.Report{Lease: j.Lease, State: testtrain.Waiting}))
	}
}

// The job waits from the time when the train was on.
func TestMongo_SwitchedOff(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(t, first, "browser")
	f.On = false
	require.Nil(t, f.take(t, rn))
	f.On = true
	require.NotNil(t, f.take(t, rn))
}
