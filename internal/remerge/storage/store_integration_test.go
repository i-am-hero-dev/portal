//go:build integration

package storage_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/remerge"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

const head = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

func setup(t *testing.T) *remerge.Store {
	t.Helper()
	s := remerge.NewStore(dockermongo.OwnDatabase(t))
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

func want(t *testing.T, s *remerge.Store, sha string) *remerge.Job {
	t.Helper()
	j, err := s.Want(context.Background(), &remerge.Job{TenantID: "acme", OwnerID: "alice", TaskID: bson.NewObjectID(), Repo: "acme/shop", SHA: sha, CreatedAt: utc.Now()})
	require.NoError(t, err)
	return j
}

func machine(owner string) *model.Runner {
	return &model.Runner{ID: bson.NewObjectID(), TenantID: "acme", OwnerID: owner}
}

func report(j *remerge.Job, outcome, patch string) *proto.ResolutionReport {
	return &proto.ResolutionReport{Lease: j.Lease, Outcome: outcome, Patch: patch}
}

func TestMongo_TwoBuildersShareOneJob(t *testing.T) {
	s := setup(t)
	var a, b *remerge.Job
	var both sync.WaitGroup
	both.Go(func() { a = want(t, s, head) })
	both.Go(func() { b = want(t, s, head) })
	both.Wait()

	assert.Equal(t, a.ID, b.ID)
	other := want(t, s, "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2")
	assert.NotEqual(t, a.ID, other.ID, "a new head has its own job")
}

func TestMongo_OnlyOneMachineTakesAJob(t *testing.T) {
	s, ctx := setup(t), context.Background()
	want(t, s, head)
	_, err := s.Take(ctx, machine("bob"), utc.Now())
	require.ErrorIs(t, err, remerge.ErrNoJob, "another person's machine")

	errs := make([]error, 2)
	var both sync.WaitGroup
	for i := range errs {
		both.Go(func() { _, errs[i] = s.Take(ctx, machine("alice"), utc.Now()) })
	}
	both.Wait()

	assert.True(t, (errs[0] == nil) != (errs[1] == nil), "one gets it: %v", errs)
}

func TestMongo_ASilentMachineCannotReportLate(t *testing.T) {
	s, ctx := setup(t), context.Background()
	job := want(t, s, head)
	first, second := machine("alice"), machine("alice")
	old, err := s.Take(ctx, first, utc.Now())
	require.NoError(t, err)
	now, err := s.Take(ctx, second, utc.Now().Add(remerge.Silence+time.Second))
	require.NoError(t, err)

	require.ErrorIs(t, s.Report(ctx, first, job.ID, report(old, proto.ResolutionNone, "")), remerge.ErrNotYours)
	require.NoError(t, s.Report(ctx, second, job.ID, report(now, proto.ResolutionPatch, "diff")))
	require.ErrorIs(t, s.Report(ctx, second, job.ID, report(now, proto.ResolutionNone, "")), remerge.ErrNotYours, "a repeat after a lost answer")

	got := want(t, s, head)
	assert.Equal(t, []string{remerge.Done, proto.ResolutionPatch, "diff"}, []string{got.State, got.Outcome, got.Patch}, "a result is never replaced")
}

func TestMongo_AFailedJobIsTriedAgain(t *testing.T) {
	s, ctx := setup(t), context.Background()
	rn := machine("alice")
	job := want(t, s, head)
	now := utc.Now()
	for range remerge.MaxLeases {
		_, err := s.Take(ctx, rn, now)
		require.NoError(t, err)
		now = now.Add(remerge.Silence + time.Second)
	}
	_, err := s.Take(ctx, rn, now)
	require.ErrorIs(t, err, remerge.ErrNoJob)
	got, err := s.Get(ctx, "acme", job.ID)
	require.NoError(t, err)
	assert.Equal(t, proto.ResolutionUnavailable, got.Outcome, "silent machines end it")

	assert.Equal(t, remerge.Waiting, want(t, s, head).State)
	taken, err := s.Take(ctx, rn, now)
	require.NoError(t, err)
	task, err := s.Working(ctx, rn, taken.ID, "acme/shop")
	require.NoError(t, err)
	assert.Equal(t, taken.TaskID, task)
	_, err = s.Working(ctx, rn, taken.ID, "acme/other")
	require.ErrorIs(t, err, remerge.ErrNoJob)
}

func TestMongo_LeaseNumbersDoNotComeBack(t *testing.T) {
	s, ctx := setup(t), context.Background()
	rn := machine("alice")
	job := want(t, s, head)
	old, err := s.Take(ctx, rn, utc.Now())
	require.NoError(t, err)
	require.NoError(t, s.Report(ctx, rn, job.ID, report(old, proto.ResolutionUnavailable, "")))
	want(t, s, head)
	now, err := s.Take(ctx, rn, utc.Now())
	require.NoError(t, err)

	require.ErrorIs(t, s.Report(ctx, rn, job.ID, report(old, proto.ResolutionUnavailable, "")), remerge.ErrNotYours, "the late copy")
	require.NoError(t, s.Report(ctx, rn, job.ID, report(now, proto.ResolutionNone, "")))
}
