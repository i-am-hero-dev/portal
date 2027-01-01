package prci

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/tenant"
)

var noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func sha(c string) string { return strings.Repeat(c, 40) }

func result(id int64, started time.Time, passed bool) *model.CIResult {
	return &model.CIResult{RunID: id, Check: "build", Passed: passed, StartedAt: started, EndedAt: started.Add(7 * time.Minute)}
}

// world is the pull request 7 of DEMO-1 at the commit b, which had a before.
type world struct {
	t     *testing.T
	store *mocks.Storage
	rec   *model.Delivery            // what the next read finds
	saves int                        // how many records were stored
	at    map[string]*model.CIResult // what GitHub says, by commit
	err   error
	asked int
	told  int
}

func (w *world) Result(_ context.Context, tenantID, _, sha string) (*model.CIResult, error) {
	w.asked++
	if tenantID != "acme" {
		return nil, errors.New("another tenant")
	}
	return w.at[sha], w.err
}

func (w *world) Publish(context.Context, *evmodel.Event) error { w.told++; return nil }
func (w *world) Close() error                                  { return nil }

func newWorld(t *testing.T) (w *world, run func(commit string) error) {
	t.Helper()
	id := bson.NewObjectID()
	w = &world{t: t, store: mocks.NewStorage(t), at: map[string]*model.CIResult{}, rec: &model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: []model.PR{
		{Repo: "Acme/App", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha("b"), OldHeads: []string{sha("a")}},
	}}}
	w.store.EXPECT().Find(ofAcme, id).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Delivery, error) {
		return copyOf(w.t, w.rec), nil
	}).Maybe()
	a := &Activity{GitHub: w, Records: w.store, Publisher: w}
	return w, func(commit string) error {
		return a.Run(t.Context(), Input{TenantID: "acme", TaskID: id.Hex(), Repo: "acme/app", SHA: commit})
	}
}

// ofAcme: a read outside of a request has to name the tenant itself.
var ofAcme = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "acme" })

// stores expects one more record to be stored, and the caller to get err for it.
func (w *world) stores(err error) {
	w.t.Helper()
	w.store.EXPECT().Save(ofAcme, mock.Anything).RunAndReturn(func(_ context.Context, d *model.Delivery) error {
		assert.Equal(w.t, w.rec.Version, d.Version, "changed from what was read last")
		w.rec = copyOf(w.t, d)
		w.rec.Version++
		w.saves++
		if err == nil {
			d.Version++
		}
		return err
	}).Once()
}

// refuses expects a save that comes after somebody else changed the record.
func (w *world) refuses(change func(d *model.Delivery)) {
	w.t.Helper()
	w.store.EXPECT().Save(ofAcme, mock.Anything).RunAndReturn(func(context.Context, *model.Delivery) error {
		change(w.rec)
		w.rec.Version++
		return delivery.ErrStale
	}).Once()
}

// copyOf is the record as the database gives it back: it shares nothing with d.
func copyOf(t *testing.T, d *model.Delivery) *model.Delivery {
	t.Helper()
	raw, err := bson.Marshal(d)
	require.NoError(t, err)
	var out model.Delivery
	require.NoError(t, bson.Unmarshal(raw, &out))
	return &out
}

func (w *world) ci() *model.CIResult { return w.rec.PRs[0].CI }

func TestRead_ALateRunOfAnOlderHead(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("a")], w.at[sha("b")] = result(9, noon.Add(time.Hour), false), result(2, noon, true)
	w.stores(nil)
	require.NoError(t, run(sha("b")))
	require.True(t, w.ci().Passed)
	require.NoError(t, run(sha("a")))
	assert.Equal(t, int64(2), w.ci().RunID)
	assert.Equal(t, 1, w.asked, "GitHub is not asked for a commit that is no head")
}

// Whichever event comes last, both reads see all runs, and an older answer of GitHub that
// is stored later changes nothing.
func TestRead_TheOrderOfTheEvents(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(2, noon.Add(time.Minute), true)
	w.stores(nil)
	require.NoError(t, run(sha("b")))
	w.at[sha("b")] = result(1, noon, false)
	require.NoError(t, run(sha("b")))
	assert.True(t, w.ci().Passed)
	assert.Equal(t, 1, w.saves)
}

func TestRead_ACancelledRunIsNoResult(t *testing.T) {
	w, run := newWorld(t)
	require.NoError(t, run(sha("b"))) // GitHub has no run that passed or failed
	assert.Nil(t, w.ci())
	assert.Zero(t, w.saves)
	w.at[sha("b")] = result(1, noon, true)
	w.stores(nil)
	require.NoError(t, run(sha("b")), "the next run at the same commit")
	w.at[sha("b")] = nil
	require.NoError(t, run(sha("b")))
	assert.True(t, w.ci().Passed, "it is not taken away")
}

func TestRead_TheAnswerOfTheSaveIsLost(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(1, noon, true)
	w.stores(errors.New("no answer"))
	require.Error(t, run(sha("b")))
	require.NoError(t, run(sha("b")))
	assert.Equal(t, 1, w.saves)
	require.NotNil(t, w.ci())
}

func TestRead_TellsThePageOnce(t *testing.T) {
	w, run := newWorld(t)
	w.at[sha("b")] = result(1, noon, true)
	w.stores(nil)
	for range 2 {
		require.NoError(t, run(sha("b")))
	}
	assert.Equal(t, 1, w.told)
}

func TestRead_WhatIsTriedAgain(t *testing.T) {
	w, run := newWorld(t)
	var final *temporal.ApplicationError
	for _, w.err = range []error{delivery.ErrNoAccess, &prpolicy.CIError{Why: errors.New("no label")}} {
		require.ErrorAs(t, run(sha("b")), &final)
		assert.True(t, final.NonRetryable())
	}
	w.err = errors.New("GitHub is away")
	require.ErrorIs(t, run(sha("b")), w.err)
}

func reads(t *testing.T, on func(n int, env *testsuite.TestWorkflowEnvironment)) int {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env, n := suite.NewTestWorkflowEnvironment(), 0
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: ActivityName})
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) error {
		n++
		on(n, env)
		return nil
	})
	env.ExecuteWorkflow(Workflow, Input{TenantID: "acme"})
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	return n
}

func TestStarter_AnEventDuringARead(t *testing.T) {
	assert.Equal(t, 2, reads(t, func(int, *testsuite.TestWorkflowEnvironment) {}))
	for _, during := range []int{1, 2} {
		got := reads(t, func(n int, env *testsuite.TestWorkflowEnvironment) {
			if n == during {
				env.SignalWorkflow(readSignal, nil)
			}
		})
		assert.Equal(t, during+2, got, "a read starts after an event during read %d", during)
	}
}

type starts struct {
	client.Client
	id, signal string
	in         Input
}

//nolint:gocritic // the client.Client interface fixes this signature
func (s *starts) SignalWithStartWorkflow(_ context.Context, id, signal string, _ any, _ client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
	s.id, s.signal, s.in = id, signal, args[0].(Input)
	return nil, nil
}

func TestStarter_OneWorkflowPerCommit(t *testing.T) {
	tc, id := &starts{}, bson.NewObjectID()
	require.NoError(t, (&Starter{TC: tc}).Read(tenant.Set(t.Context(), "acme"), id, "Acme/App", sha("a")))
	assert.Equal(t, "prci-"+id.Hex()+"-acme/app-"+sha("a"), tc.id)
	assert.Equal(t, readSignal, tc.signal)
	assert.Equal(t, Input{TenantID: "acme", TaskID: id.Hex(), Repo: "Acme/App", SHA: sha("a")}, tc.in)
}
