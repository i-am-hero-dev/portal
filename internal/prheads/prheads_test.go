package prheads

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

type oneRecord struct {
	delivery.Storage
	rec model.Delivery
}

func (o *oneRecord) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	d := o.rec
	d.PRs, d.Branches = slices.Clone(o.rec.PRs), slices.Clone(o.rec.Branches)
	return &d, nil
}

func (o *oneRecord) Save(_ context.Context, d *model.Delivery) error {
	o.rec = *d
	return nil
}

// world is one open pull request, #3, with the head a in the record.
type world struct {
	recs     *oneRecord
	live     string
	state    string
	base     string
	err      error
	then     func()
	told     []string // what Moves was called for: tenant, repo and pull requests
	tellFail error
	judged   int
}

func (w *world) Head(context.Context, string, string, int) (model.Live, error) {
	if w.then != nil {
		w.then()
	}
	return model.Live{SHA: w.live, State: w.state, Base: w.base}, w.err
}

func (w *world) HeadMoved(ctx context.Context, _ bson.ObjectID, repo string, prs []int) error {
	w.told = append(w.told, fmt.Sprint(tenant.Get(ctx), " ", repo, prs))
	return w.tellFail
}

func newWorld(live string) (w *world, run func(settled bool) error) {
	id := bson.NewObjectID()
	w = &world{live: live, state: model.PROpen, recs: &oneRecord{rec: model.Delivery{
		TaskID: id, TaskKey: "DEMO-1", Branches: []model.Branch{{Repo: "Acme/App", Name: "hero/DEMO-1", LastSHA: "a"}},
		PRs: []model.PR{{Repo: "Acme/App", Number: 3, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a"}},
	}}}
	a := &Activity{GitHub: w, Records: w.recs, Moves: w, Judge: func(context.Context, bson.ObjectID) error { w.judged++; return nil }}
	return w, func(settled bool) error {
		return a.Run(context.Background(), Input{TenantID: "u1", TaskID: id.Hex(), Repo: "acme/app", Settled: settled})
	}
}

func TestActivity_GitHubDecidesWhenItIsSettled(t *testing.T) {
	w, run := newWorld("b")
	pr := &w.recs.rec.PRs[0]
	require.NoError(t, run(false))
	assert.Equal(t, "a", pr.HeadSHA, "GitHub may be behind the events")
	assert.Empty(t, w.told)

	require.NoError(t, run(true))
	pr = &w.recs.rec.PRs[0]
	assert.Equal(t, "b", pr.HeadSHA)
	assert.Equal(t, []string{"a"}, pr.OldHeads)
	assert.Equal(t, "b", w.recs.rec.Branches[0].LastSHA)
	require.NoError(t, run(true))
	assert.Equal(t, []string{"u1 acme/app[3]"}, w.told, "told once")
	assert.Equal(t, 1, w.judged, "a check of b that came before was of no known head")
}

func TestActivity_AHintThatIsRightIsToldAtOnce(t *testing.T) {
	w, run := newWorld("b")
	w.recs.rec.PRs[0].HeadSHA, w.recs.rec.PRs[0].HeadChanges = "b", 1
	w.recs.rec.Branches[0].LastSHA = "b"
	w.tellFail = errors.New("down")
	require.ErrorContains(t, run(false), "down")
	assert.Zero(t, w.recs.rec.PRs[0].HeadTold)
	w.tellFail = nil
	require.NoError(t, run(false))
	assert.Len(t, w.told, 2, "a failure is tried again")
	assert.Equal(t, 1, w.recs.rec.PRs[0].HeadTold)
	require.NoError(t, run(true))
	assert.Zero(t, w.judged, "a new commit is judged by its checks")
}

func TestActivity_LeavesAlone(t *testing.T) {
	w, run := newWorld("b")
	w.then = func() { w.recs.rec.PRs[0].HeadSHA = "c" }
	require.NoError(t, run(true))
	assert.Equal(t, "c", w.recs.rec.PRs[0].HeadSHA, "an event came during the read")
	assert.Empty(t, w.told)

	w, run = newWorld("a")
	require.NoError(t, run(true))
	assert.Empty(t, w.told, "nothing changed")
}

// The event that it was closed is lost.
func TestActivity_AClosedPullRequestIsNotTheTasksAnyMore(t *testing.T) {
	w, run := newWorld("b")
	w.state = model.PRClosed
	require.NoError(t, run(false))
	assert.Equal(t, model.PROpen, w.recs.rec.PRs[0].State, "GitHub may be behind")
	require.NoError(t, run(true))
	assert.Equal(t, []string{model.PRClosed, "b"}, []string{w.recs.rec.PRs[0].State, w.recs.rec.PRs[0].HeadSHA})
	assert.Empty(t, w.told)

	w, run = newWorld("a")
	w.state = model.PRClosed
	w.then = func() { w.recs.rec.PRs[0].At = w.recs.rec.PRs[0].At.Add(time.Second) }
	require.NoError(t, run(true))
	assert.Equal(t, model.PROpen, w.recs.rec.PRs[0].State, "opened again during the read")
}

func TestActivity_AnotherBaseIsRecorded(t *testing.T) {
	w, run := newWorld("a")
	w.base = "next"
	require.NoError(t, run(false))
	assert.Empty(t, w.recs.rec.PRs[0].Base, "GitHub may be behind")
	require.NoError(t, run(true))
	assert.Equal(t, "next", w.recs.rec.PRs[0].Base)
	assert.Empty(t, w.told, "the commit is the same")
	assert.Equal(t, 1, w.judged)
}

func TestActivity_TheBranchFollowsTheHead(t *testing.T) {
	w, run := newWorld("a")
	w.recs.rec.Branches[0].LastSHA = "0" // a late push
	require.NoError(t, run(false))
	assert.Equal(t, "a", w.recs.rec.Branches[0].LastSHA)
	assert.Empty(t, w.told)
	require.NoError(t, run(true))
	assert.Zero(t, w.judged, "its push was only on the way")

	w.recs.rec.Branches[0].LastSHA = "0"
	require.NoError(t, run(true))
	require.NoError(t, run(true))
	assert.Equal(t, 1, w.judged, "the gate compares the branch too")

	w.recs.rec.Branches = append(w.recs.rec.Branches, model.Branch{Repo: "acme/app", Name: "hero/DEMO-1", LastSHA: "0"})
	require.NoError(t, run(false))
	assert.Equal(t, "a", w.recs.rec.Branches[1].LastSHA, "each entry of the branch")
}

func TestActivity_OnePullRequestThatCannotBeRead(t *testing.T) {
	w, run := newWorld("b")
	other := w.recs.rec.PRs[0]
	other.Number = 4
	w.recs.rec.PRs = append(w.recs.rec.PRs, other)
	calls := 0
	w.then = func() {
		calls++
		w.err = nil
		if calls == 1 {
			w.err = errors.New("404")
		}
	}
	require.ErrorContains(t, run(true), "PR #3: 404", "tried again")
	assert.Equal(t, "a", w.recs.rec.PRs[0].HeadSHA)
	assert.Equal(t, "b", w.recs.rec.PRs[1].HeadSHA)
	assert.Len(t, w.told, 1)
}

func TestActivity_NoAccessIsNotTriedAgain(t *testing.T) {
	w, run := newWorld("b")
	var final *temporal.ApplicationError
	w.err = fmt.Errorf("%w: not installed", delivery.ErrNoAccess)
	require.ErrorAs(t, run(true), &final)
	assert.True(t, final.NonRetryable())
	w.err = errors.New("502")
	err := run(true)
	require.ErrorContains(t, err, "502")
	assert.NotErrorAs(t, err, &final)
}

// runWorkflow returns the Settled of each read. on is called before each one.
func runWorkflow(t *testing.T, on func(n int, env *testsuite.TestWorkflowEnvironment) error) ([]bool, error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	var reads []bool
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: ActivityName})
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) error {
		reads = append(reads, in.Settled)
		return on(len(reads), env)
	})
	env.ExecuteWorkflow(Workflow, Input{TenantID: "u1"})
	require.True(t, env.IsWorkflowCompleted())
	return reads, env.GetWorkflowError()
}

func TestWorkflow_ReadsAgainAfterTheLastEvent(t *testing.T) {
	reads, err := runWorkflow(t, func(int, *testsuite.TestWorkflowEnvironment) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, []bool{false, true}, reads)

	reads, err = runWorkflow(t, func(n int, env *testsuite.TestWorkflowEnvironment) error {
		if n == 1 || n == 3 { // during the first read, and during the settled one
			env.SignalWorkflow(readSignal, nil)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []bool{false, false, true, false, true}, reads)
}

func TestWorkflow_ReadsAgainAfterAFailure(t *testing.T) {
	refused := temporal.NewNonRetryableApplicationError("no access", "NoAccess", nil)
	reads, err := runWorkflow(t, func(n int, _ *testsuite.TestWorkflowEnvironment) error {
		if n == 1 {
			return refused
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []bool{false, true}, reads, "one pull request that cannot be read does not end it")

	reads, err = runWorkflow(t, func(n int, env *testsuite.TestWorkflowEnvironment) error {
		if n == 2 {
			env.SignalWorkflow(readSignal, nil)
			return refused
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []bool{false, true, false, true}, reads, "an event during the failed read")

	reads, err = runWorkflow(t, func(int, *testsuite.TestWorkflowEnvironment) error { return refused })
	require.ErrorContains(t, err, "no access")
	assert.Equal(t, []bool{false, true}, reads)
}

type starts struct {
	client.Client
	id, queue, signal string
	in                Input
	fail              error
}

//nolint:gocritic // the client.Client interface fixes this signature
func (s *starts) SignalWithStartWorkflow(_ context.Context, id, signal string, _ any, o client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
	s.id, s.signal, s.queue, s.in = id, signal, o.TaskQueue, args[0].(Input)
	return nil, s.fail
}

func TestStarter_OneWorkflowPerTaskAndRepo(t *testing.T) {
	tc, id := &starts{}, bson.NewObjectID()
	s := &Starter{TC: tc, Queue: "q"}
	ctx := tenant.Set(t.Context(), "u1")
	require.NoError(t, s.Read(ctx, id, "Acme/App"))
	assert.Equal(t, []string{"prheads-" + id.Hex() + "-acme/app", readSignal, "q"}, []string{tc.id, tc.signal, tc.queue})
	assert.Equal(t, Input{TenantID: "u1", TaskID: id.Hex(), Repo: "Acme/App"}, tc.in)
	tc.fail = errors.New("down")
	require.ErrorContains(t, s.Read(ctx, id, "acme/app"), "down")
}
