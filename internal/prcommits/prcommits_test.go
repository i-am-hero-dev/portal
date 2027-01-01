package prcommits

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

type oneRecord struct {
	Records
	rec    model.Delivery
	tenant string
	saves  int
}

func (o *oneRecord) Find(ctx context.Context, _ bson.ObjectID) (*model.Delivery, error) {
	o.tenant = tenant.Get(ctx)
	d := o.rec
	d.PRs = append([]model.PR(nil), o.rec.PRs...)
	return &d, nil
}

func (o *oneRecord) Save(_ context.Context, d *model.Delivery) error {
	o.saves++
	o.rec = *d
	return nil
}

type github struct {
	list  []Commit
	err   error
	calls int
	then  func()

	history    []Commit
	historyErr error
	asked      []string
}

func (g *github) History(_ context.Context, _, _, sha string) ([]Commit, error) {
	g.asked = append(g.asked, sha)
	return g.history, g.historyErr
}

func (g *github) PRCommits(context.Context, string, string, int) ([]Commit, error) {
	g.calls++
	if g.then != nil {
		g.then()
	}
	return g.list, g.err
}

// line lists commits that were made one on top of the other.
func line(shas ...string) []Commit {
	list := make([]Commit, 0, len(shas))
	parent := "main"
	for _, sha := range shas {
		list = append(list, Commit{SHA: sha, Parents: []string{parent}})
		parent = sha
	}
	return list
}

func world(shas ...string) (*Activity, *oneRecord, *github, Input) {
	id := bson.NewObjectID()
	recs := &oneRecord{rec: model.Delivery{TaskID: id, PRs: []model.PR{{Repo: "Acme/App", Number: 3, State: model.PRMerged, HeadSHA: "c", MergeSHA: "e"}}}}
	gh := &github{list: line(shas...)}
	return &Activity{GitHub: gh, Records: recs}, recs, gh, Input{TenantID: "u1", TaskID: id.Hex(), Repo: "acme/app", PR: 3}
}

func TestActivity_RecordsTheListOnce(t *testing.T) {
	a, recs, gh, in := world("a", "c")
	require.NoError(t, a.Run(t.Context(), in))
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, []string{"a", "c"}, recs.rec.PRs[0].Commits)
	require.Equal(t, "u1", recs.tenant)
	require.Equal(t, 1, gh.calls)
	require.Equal(t, 1, recs.saves)
}

func TestActivity_LeavesOutWhatItCannotProve(t *testing.T) {
	a, recs, gh, in := world("a", "b")
	require.ErrorContains(t, a.Run(t.Context(), in), "do not have its head yet", "tried again")
	require.Empty(t, recs.rec.PRs[0].Commits)

	require.Empty(t, gh.asked, "a short list without the head is only behind")

	a, recs, gh, in = world("a", "c")
	gh.then = func() { recs.rec.PRs[0].HeadSHA = "d" }
	require.NoError(t, a.Run(t.Context(), in))
	require.Empty(t, recs.rec.PRs[0].Commits, "the list was of another head")

	a, recs, gh, in = world("a", "c")
	recs.rec.PRs[0].State = model.PROpen
	require.NoError(t, a.Run(t.Context(), in))
	require.Zero(t, gh.calls, "an open pull request can still change")
}

// numbered are more commits than GitHub lists for a pull request.
func numbered() []string {
	shas := make([]string, MaxListed)
	for i := range shas {
		shas[i] = fmt.Sprint(i)
	}
	return shas
}

// A full list without the head is either cut off or from before a forced push.
func TestActivity_FullListWithoutTheHeadProvesNothing(t *testing.T) {
	a, recs, gh, in := world(numbered()...) // the old branch; c replaced all of it
	require.ErrorContains(t, a.Run(t.Context(), in), "do not have its head yet")
	require.Empty(t, recs.rec.PRs[0].Commits)
	gh.list = line("c")
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, []string{"c"}, recs.rec.PRs[0].Commits, "the next try has the fresh list")

	a, recs, gh, in = world(numbered()...)
	gh.history = []Commit{{SHA: "c", Parents: []string{"main"}}, {SHA: "main"}}
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, []string{"c"}, gh.asked)
	require.Equal(t, []string{"c", "main"}, recs.rec.PRs[0].Commits, "none of the replaced ones")

	shas := append(numbered(), "c") // one more than GitHub lists
	a, recs, gh, in = world(shas[:MaxListed]...)
	gh.history = line(shas...)
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, shas, recs.rec.PRs[0].Commits)
}

// The list is from before a forced push that took commits off the branch.
func TestActivity_OnlyWhatTheHeadIsMadeOf(t *testing.T) {
	a, recs, _, in := world("a", "c", "gone")
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, []string{"a", "c"}, recs.rec.PRs[0].Commits)

	a, recs, gh, in := world()
	gh.list = []Commit{{SHA: "a", Parents: []string{"main"}}, {SHA: "b", Parents: []string{"main"}}, {SHA: "x", Parents: []string{"a"}}, {SHA: "c", Parents: []string{"a", "b"}}}
	require.NoError(t, a.Run(t.Context(), in))
	require.Equal(t, []string{"a", "b", "c"}, recs.rec.PRs[0].Commits, "both sides of a merge")
}

func TestActivity_NoAccessIsNotTriedAgain(t *testing.T) {
	a, _, gh, in := world()
	gh.err = fmt.Errorf("%w: not installed", ErrNoAccess)
	var final *temporal.ApplicationError
	require.ErrorAs(t, a.Run(t.Context(), in), &final)
	require.True(t, final.NonRetryable())

	gh.err = errors.New("502")
	require.ErrorContains(t, a.Run(t.Context(), in), "502")
	in.TaskID = "x"
	require.ErrorAs(t, a.Run(t.Context(), in), &final)
}

// The access can go between the two reads.
func TestActivity_NoAccessToTheHistoryIsNotTriedAgain(t *testing.T) {
	a, recs, gh, in := world(numbered()...)
	gh.historyErr = fmt.Errorf("%w: not installed", ErrNoAccess)
	var final *temporal.ApplicationError
	require.ErrorAs(t, a.Run(t.Context(), in), &final)
	require.True(t, final.NonRetryable())
	require.Equal(t, "NoAccess", final.Type())
	require.Equal(t, []string{"c"}, gh.asked)

	gh.historyErr = errors.New("502")
	err := a.Run(t.Context(), in)
	require.ErrorContains(t, err, "502")
	require.NotErrorAs(t, err, &final, "tried again")
	require.Empty(t, recs.rec.PRs[0].Commits)
}

func TestWorkflow_TriesAgain(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(context.Context, Input) error { return nil }, activity.RegisterOptions{Name: ActivityName})
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(errors.New("behind")).Times(3)
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(nil).Once()
	env.ExecuteWorkflow(Workflow, Input{TenantID: "u1"})
	require.NoError(t, env.GetWorkflowError())
	env.AssertExpectations(t)
}

type starts struct {
	client.Client
	ids  []string
	in   Input
	fail error
}

//nolint:gocritic // the client.Client interface fixes this signature
func (s *starts) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
	s.ids, s.in = append(s.ids, o.ID+" "+o.TaskQueue), args[0].(Input)
	return nil, s.fail
}

func TestStarter_OneWorkflowPerPullRequestOfATask(t *testing.T) {
	tc, id := &starts{}, bson.NewObjectID()
	s := &Starter{TC: tc, Queue: "q"}
	ctx := tenant.Set(t.Context(), "u1")
	require.NoError(t, s.Read(ctx, id, "acme/app", 3))
	require.Equal(t, []string{"prcommits-" + id.Hex() + "-acme/app-3 q"}, tc.ids)
	require.Equal(t, Input{TenantID: "u1", TaskID: id.Hex(), Repo: "acme/app", PR: 3}, tc.in)
	tc.fail = errors.New("down")
	require.ErrorContains(t, s.Read(ctx, id, "acme/app", 3), "down")
}
