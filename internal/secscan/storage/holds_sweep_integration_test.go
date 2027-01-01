//go:build integration

package storage_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	releasemodel "iamhero.dev/internal/release/model"
	releasesvc "iamhero.dev/internal/release/service"
	releasemocks "iamhero.dev/internal/release/service/mocks"
	releasestore "iamhero.dev/internal/release/storage"
	"iamhero.dev/internal/secscan/holds"
	scanmocks "iamhero.dev/internal/secscan/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var prodSHA, headSHA = strings.Repeat("a", 40), strings.Repeat("b", 40)

type holdRig struct {
	ctx     context.Context
	ses     *mg.Session
	db      string
	project bson.ObjectID
	store   *storage.Mongo
	marks   *releasestore.Marks
	told    atomic.Int32 // two sweeps may tell at once
	read    atomic.Int32
}

// newHoldRig has a project whose line is production and one commit after it.
func newHoldRig(t *testing.T) *holdRig {
	t.Helper()
	ses := dockermongo.OwnDatabase(t)
	r := &holdRig{ctx: tenant.Set(context.Background(), "alice"), ses: ses, db: ses.Collection("release_lines").Database().Name(),
		project: bson.NewObjectID(), store: storage.New(ses), marks: releasestore.NewMarks(ses)}
	require.NoError(t, r.store.EnsureIndexes(r.ctx))
	require.NoError(t, r.marks.EnsureIndexes(r.ctx))
	lines := releasestore.NewLines(ses)
	require.NoError(t, lines.SetProduction(r.ctx, r.project, "acme/shop", prodSHA, utc.Now()))
	require.NoError(t, lines.SaveRead(r.ctx, &releasemodel.Line{ProjectID: r.project, Repo: "acme/shop", Base: prodSHA, Head: headSHA,
		Commits: []releasemodel.Commit{{SHA: headSHA}}}))
	return r
}

// sweeper works on the database through the connection, which may lose writes.
func (r *holdRig) sweeper(t *testing.T, faulty *faults.Mongo) *holds.Sweeper {
	t.Helper()
	ses, store := r.ses, r.store
	if faulty != nil {
		ses = faulty.Session()
		store = storage.New(ses)
	}
	lines := releasestore.NewLines(ses)
	svc, err := releasesvc.New(&releasesvc.Config{Lines: lines, All: lines, Marks: releasestore.NewMarks(ses), Logger: zap.NewNop(),
		Tasks: releasemocks.NewTasks(t), Verdicts: releasemocks.NewVerdicts(t), Deliveries: releasemocks.NewDeliveries(t), Uses: releasemocks.NewRepoUses(t),
		Repos:   func(context.Context, bson.ObjectID) ([]string, error) { return nil, nil },
		Changed: func(context.Context, string, bson.ObjectID) { r.told.Add(1) },
		Refresh: func(context.Context, string) error { r.read.Add(1); return nil },
	}, "")
	require.NoError(t, err)
	return &holds.Sweeper{Store: store, Lines: lines, Release: svc, Now: utc.Now, Log: zap.NewNop()}
}

// secret stores a finding of the rule secret on the commit after production, with its task.
func (r *holdRig) secret(t *testing.T, line int, key string) {
	t.Helper()
	require.NoError(t, r.store.AddFindings(r.ctx, []model.Finding{{ProjectID: r.project, Repo: "acme/shop", SHA: headSHA, Rule: "secret",
		Path: "app/config.go", PathID: "p1", Line: line, FoundAt: utc.Now().Add(-time.Minute)}}))
	waiting, err := r.store.Waiting(r.ctx, 100)
	require.NoError(t, err)
	for _, f := range waiting {
		require.NoError(t, r.store.Linked(r.ctx, f.ID, key))
	}
}

func (r *holdRig) open(t *testing.T) []releasemodel.Mark {
	t.Helper()
	got, err := r.marks.Open(r.ctx, r.project, []string{headSHA})
	require.NoError(t, err)
	return got
}

func (r *holdRig) findings(t *testing.T) []model.Finding {
	t.Helper()
	got, _, err := r.store.Findings(r.ctx, r.project, 100)
	require.NoError(t, err)
	return got
}

func run(t *testing.T, r *holdRig, s *holds.Sweeper) int {
	t.Helper()
	failed, err := s.Sweep(context.Background())
	require.NoError(t, err)
	return failed
}

func TestHolds_ASecretAfterProductionHoldsItsCommit(t *testing.T) {
	r := newHoldRig(t)
	r.secret(t, 1, "DEMO-7")
	r.secret(t, 2, "DEMO-8")
	s := r.sweeper(t, nil)
	assert.Zero(t, run(t, r, s))

	open := r.open(t)
	require.Len(t, open, 2, "each finding has its own hold")
	assert.Contains(t, open[0].Reason+open[1].Reason, "DEMO-7")
	assert.NotContains(t, open[0].Reason, "config.go")
	assert.Positive(t, r.told.Load())
	assert.Positive(t, r.read.Load())
	for _, f := range r.findings(t) {
		assert.Equal(t, model.Held, f.Hold)
		require.NotNil(t, f.HoldID)
	}

	_, err := r.marks.Clear(r.ctx, r.project, open[0].ID, &actor.Actor{ID: "bob", Type: actor.TypeUser}, utc.Now(), false)
	require.NoError(t, err)
	assert.Zero(t, run(t, r, s))
	r.secret(t, 1, "DEMO-7") // the next scan reads the line again
	assert.Zero(t, run(t, r, s))
	assert.Len(t, r.open(t), 1, "the cleared one stays cleared and the other one still holds")
}

// Whichever write loses its answer, the commit ends with one hold and the finding held.
func TestHolds_ALostAnswerMakesNoSecondHold(t *testing.T) {
	for name, lose := range map[string]struct {
		coll string
		nth  int
	}{"holding": {"security_findings", 1}, "the hold": {"release_marks", 1}, "held": {"security_findings", 2}} {
		t.Run(name, func(t *testing.T) {
			r := newHoldRig(t)
			r.secret(t, 1, "DEMO-7")
			db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
			broken := r.sweeper(t, db)
			db.LoseAnswer(lose.coll, lose.nth)
			assert.Equal(t, 1, run(t, r, broken))

			// Production has the commit by now; what was decided stays decided.
			require.NoError(t, releasestore.NewLines(r.ses).SetProduction(r.ctx, r.project, "acme/shop", headSHA, utc.Now()))
			s := r.sweeper(t, nil)
			var wg sync.WaitGroup
			for range 2 {
				wg.Go(func() { _, err := s.Sweep(context.Background()); assert.NoError(t, err) })
			}
			wg.Wait()
			open := r.open(t)
			require.Len(t, open, 1)
			got := r.findings(t)
			assert.Equal(t, model.Held, got[0].Hold)
			assert.Equal(t, open[0].ID, *got[0].HoldID)
		})
	}
}

// A person clears the hold before the finding stored it: it stays cleared.
func TestHolds_ClearedBeforeHeldIsStored(t *testing.T) {
	r := newHoldRig(t)
	r.secret(t, 1, "DEMO-7")
	db := faults.NewMongo(t, dockermongo.SharedURI(t), r.db)
	broken := r.sweeper(t, db)
	db.Fail("security_findings", 2) // holding is stored and the hold is set, held is not
	assert.Equal(t, 1, run(t, r, broken))
	open := r.open(t)
	require.Len(t, open, 1)
	_, err := r.marks.Clear(r.ctx, r.project, open[0].ID, &actor.Actor{ID: "bob", Type: actor.TypeUser}, utc.Now(), false)
	require.NoError(t, err)

	assert.Zero(t, run(t, r, r.sweeper(t, nil)))
	assert.Empty(t, r.open(t))
	assert.Equal(t, open[0].ID, *r.findings(t)[0].HoldID)
}

// Twenty that keep failing in one queue do not keep a new secret waiting.
func TestHolds_NeitherQueueBlocksTheOther(t *testing.T) {
	r := newHoldRig(t)
	for i := range 20 {
		r.secret(t, i+1, "DEMO-7")
	}
	for _, f := range r.findings(t) {
		won, err := r.store.DecideHold(r.ctx, f.ID, model.HoldPending, model.HoldHolding, nil)
		require.NoError(t, err)
		require.True(t, won)
	}
	// A mark can never be stored for a short sha, so these fail at every pass.
	_, err := r.ses.Collection("security_findings").
		UpdateMany(r.ctx, bson.D{}, bson.D{{Key: "$set", Value: bson.D{{Key: "sha", Value: "short"}}}})
	require.NoError(t, err)
	r.secret(t, 21, "DEMO-9")

	assert.Equal(t, 19, run(t, r, r.sweeper(t, nil)))
	assert.Len(t, r.open(t), 1, "the newer one is held at once")
}

// Twenty that stay pending give the newer secret its turn at the second sweep.
func TestHolds_PendingOnesTakeTurns(t *testing.T) {
	r := newHoldRig(t)
	for i := range 20 {
		r.secret(t, i+1, "DEMO-7")
	}
	_, err := r.ses.Collection("security_findings").
		UpdateMany(r.ctx, bson.D{}, bson.D{{Key: "$set", Value: bson.D{{Key: "sha", Value: strings.Repeat("c", 40)}}}})
	require.NoError(t, err)
	r.secret(t, 21, "DEMO-9")
	s := r.sweeper(t, nil)
	hub, repo := scanmocks.NewGitHub(t), scanmocks.NewRepo(t)
	hub.EXPECT().OpenScan(mock.Anything, "alice", r.project, "acme/shop").Return(repo, nil)
	repo.EXPECT().Between(mock.Anything, prodSHA, strings.Repeat("c", 40), 1).Return(nil, 1, true, nil)
	s.GitHub = hub

	assert.Zero(t, run(t, r, s))
	assert.Empty(t, r.open(t))
	assert.Zero(t, run(t, r, s))
	assert.Len(t, r.open(t), 1)
}

// A finding whose task comes late waits, however old, and then names the task.
func TestHolds_AFindingWaitsForItsTask(t *testing.T) {
	r := newHoldRig(t)
	require.NoError(t, r.store.AddFindings(r.ctx, []model.Finding{{ProjectID: r.project, Repo: "acme/shop", SHA: headSHA, Rule: "secret",
		Path: "app/config.go", PathID: "p1", Line: 1, FoundAt: utc.Now().Add(-8 * 24 * time.Hour)}}))
	s := r.sweeper(t, nil)
	assert.Zero(t, run(t, r, s))
	assert.Equal(t, model.HoldPending, r.findings(t)[0].Hold)
	require.NoError(t, r.store.Linked(r.ctx, r.findings(t)[0].ID, "DEMO-11"))
	assert.Zero(t, run(t, r, s))
	require.Len(t, r.open(t), 1)
	assert.Contains(t, r.open(t)[0].Reason, "DEMO-11")
}
