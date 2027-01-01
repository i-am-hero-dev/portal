package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

const headSHA, mergeSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

var okAt = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// closing is an approved task in review with the stores that the closing rule reads.
type closing struct {
	svc      *service.Service
	task     *taskmodel.Task
	rec      *deliverymodel.Delivery
	deployed []string          // the repos that came to production before
	checks   []*taskmodel.Task // the tasks that check it
	named    []taskmodel.CommitRef
	line     *releasemodel.Line
}

func newClosing(t *testing.T) (context.Context, *closing) {
	t.Helper()
	c := &closing{task: &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", TenantID: "alice", ProjectID: bson.NewObjectID(), Status: taskmodel.StatusReview}}
	c.rec = &deliverymodel.Delivery{TenantID: "alice", TaskID: c.task.ID, TaskKey: c.task.Key, ProjectID: c.task.ProjectID}
	deliveries, tasks, verdicts := servicemocks.NewDeliveries(t), servicemocks.NewTasks(t), servicemocks.NewVerdicts(t)
	deliveries.EXPECT().Find(mock.Anything, c.task.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
		rec := *c.rec
		return &rec, nil
	}).Maybe()
	deliveries.EXPECT().HoldingAny(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	deliveries.EXPECT().DeployedRepos(mock.Anything, c.task.ProjectID, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, repos []string) ([]string, error) {
		out := []string{}
		for _, r := range repos {
			for _, d := range c.deployed {
				if r == d {
					out = append(out, r)
				}
			}
		}
		return out, nil
	}).Maybe()
	c.named = []taskmodel.CommitRef{{SHA: headSHA}}
	lines := releasemocks.NewLines(t)
	lines.EXPECT().Get(mock.Anything, c.task.ProjectID).RunAndReturn(func(context.Context, bson.ObjectID) (*releasemodel.Line, error) {
		if c.line == nil {
			return nil, release.ErrNotFound
		}
		return c.line, nil
	}).Maybe()
	handOver := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: c.task.ID, Type: taskmodel.CommentReport, CreatedAt: okAt.Add(-time.Minute),
		Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: c.named}}
	verdicts.EXPECT().LastHandOver(mock.Anything, c.task.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Comment, error) {
		handOver.Report.Commits = c.named
		return handOver, nil
	}).Maybe()
	verdicts.EXPECT().HandedOver(mock.Anything, []bson.ObjectID{c.task.ID}).Return([]*taskmodel.Comment{handOver}, nil).Maybe()
	verdicts.EXPECT().Verdicts(mock.Anything, []bson.ObjectID{c.task.ID}).Return([]*taskmodel.Comment{{ID: bson.NewObjectID(), TaskID: c.task.ID, Type: taskmodel.CommentReview,
		CreatedAt: okAt, Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: headSHA}}}, nil).Maybe()
	tasks.EXPECT().FindChecks(mock.Anything, c.task.ID, task.MaxClosedChecks).RunAndReturn(func(context.Context, bson.ObjectID, int) ([]*taskmodel.Task, error) { return c.checks, nil }).Maybe()
	svc, err := service.New(&service.Config{
		Lines: lines, All: releasemocks.NewAllLines(t), Marks: releasemocks.NewMarks(t), Steps: releasemocks.NewSteps(t),
		Deliveries: deliveries, Tasks: tasks, Verdicts: verdicts, Uses: servicemocks.NewRepoUses(t),
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil }, Logger: zap.NewNop(),
	}, "")
	require.NoError(t, err)
	c.svc = svc
	return tenant.Set(t.Context(), "alice"), c
}

// Both an orchestrator and iamhero wait for production, but only in a repo that was
// deployed before: a library has no marker to wait for.
func TestMayClose_WaitsForProduction(t *testing.T) {
	ctx, c := newClosing(t)
	c.rec.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, HeadSHA: headSHA, MergeSHA: mergeSHA}}
	c.rec.Commits = []deliverymodel.Commit{{Repo: "acme/app", SHA: mergeSHA, OnDefault: true, At: okAt}}
	require.NoError(t, c.svc.MayClose(ctx, c.task), "nothing of the repo was ever deployed")
	require.NoError(t, c.svc.MayCloseUnread(ctx, c.task))

	c.deployed = []string{"acme/app"}
	require.ErrorIs(t, c.svc.MayClose(ctx, c.task), release.ErrWaitsForDeploy)
	require.ErrorIs(t, c.svc.MayCloseUnread(ctx, c.task), release.ErrWaitsForDeploy)

	c.rec.Commits[0].ReleasedAt = okAt.Add(time.Hour)
	require.NoError(t, c.svc.MayClose(ctx, c.task))
	require.NoError(t, c.svc.MayCloseUnread(ctx, c.task))
}

// iamhero does not close over an answer that nobody read, a session may. A manual scenario
// is left to a check task only while there is one.
func TestMayClose_AnswersAndCheckTasks(t *testing.T) {
	ctx, c := newClosing(t)
	tk := c.task
	require.NoError(t, c.svc.MayCloseUnread(ctx, tk))
	later := okAt.Add(time.Minute)
	tk.Questions = []taskmodel.Question{{ID: "Q1", AnsweredAt: &later, AnsweredWith: taskmodel.AnswerOwn, Answer: "Yes, and the old rows too."}}
	require.NoError(t, c.svc.MayClose(ctx, tk))
	require.ErrorContains(t, c.svc.MayCloseUnread(ctx, tk), "the owner answered Q1")

	tk.Questions = nil
	tk.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "look at it"}}
	require.ErrorContains(t, c.svc.MayClose(ctx, tk), "S1")
	for status, left := range map[string]bool{taskmodel.StatusCancelled: false, taskmodel.StatusSomeday: false, taskmodel.StatusTodo: true, taskmodel.StatusDone: true} {
		c.checks = []*taskmodel.Task{{ID: bson.NewObjectID(), Key: "DEMO-2", Status: status,
			Links: []taskmodel.Link{{Kind: taskmodel.LinkChecks, URL: "DEMO-1", Key: taskmodel.ChecksKey(tk.ID), Scenarios: []string{"S1"}}}}}
		err := c.svc.MayClose(ctx, tk)
		assert.Equal(t, left, err == nil, "%s: %v", status, err)
		tk.Scenarios = append(tk.Scenarios, taskmodel.Scenario{ID: "S2", Tag: "manual", Text: "added later"})
		require.ErrorContains(t, c.svc.MayClose(ctx, tk), "scenario S2", status)
		tk.Scenarios = tk.Scenarios[:1]
	}
}

// The stored line says that a listed commit is on main already; without it the task stays.
func TestMayClose_ACommitOfMainInTheHandOver(t *testing.T) {
	ctx, c := newClosing(t)
	const ofMain = "cccccccccccccccccccccccccccccccccccccccc"
	c.rec.PRs = []deliverymodel.PR{{Repo: "acme/app", Number: 1, State: deliverymodel.PRMerged, HeadSHA: headSHA, MergeSHA: mergeSHA}}
	c.rec.Commits = []deliverymodel.Commit{{Repo: "acme/app", SHA: mergeSHA, OnDefault: true, At: okAt}}
	c.named = append(c.named, taskmodel.CommitRef{SHA: ofMain})
	require.ErrorContains(t, c.svc.MayClose(ctx, c.task), "did not tell about: cccccccc")

	c.line = &releasemodel.Line{Repo: "acme/app", Shipped: []string{ofMain}}
	require.NoError(t, c.svc.MayClose(ctx, c.task))
}
