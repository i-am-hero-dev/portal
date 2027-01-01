package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func epicSetup(t *testing.T) (*EpicReviews, *epicDesk, *runDesk, *dayPlan, *taskmodel.Task) {
	t.Helper()
	now := utc.Now()
	sub := func(key, status string, tags ...taskmodel.TagPair) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Title: "part " + key, Status: status, Tags: tags}
	}
	old := now.Add(-time.Hour)
	d := newEpicDesk(t)
	d.machines = []*model.Runner{
		{ID: bson.NewObjectID(), LastSeenAt: &now, Status: model.Status{Pipelines: []string{model.CodexPipeline}}}, // cannot review yet
		{ID: bson.NewObjectID(), LastSeenAt: &old, Status: model.Status{Pipelines: []string{model.CodexPipeline, model.CodexReviews}}},
		{ID: bson.NewObjectID(), LastSeenAt: &now, Status: model.Status{Pipelines: []string{model.CodexPipeline, model.CodexReviews}}},
	}
	d.subs = []*taskmodel.Task{
		sub("DEMO-2", taskmodel.StatusReview, taskmodel.TagPair{Key: "repo", Value: "acme/Shop"}),
		sub("DEMO-3", taskmodel.StatusDone, taskmodel.TagPair{Key: "repo", Value: "acme/gone"}),
		sub("DEMO-4", taskmodel.StatusTodo), sub("DEMO-5", taskmodel.StatusReview),
	}
	d.comments[d.subs[3].ID] = []*taskmodel.Comment{{AuthorID: "tok", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, HolderID: "tok#codex-1"}}}
	st, plan := newRunDesk(t), newDayPlan(t)
	s := &EpicReviews{
		Runs: st.store, Worked: d.codex, Merged: d.deliveries, Machines: d.runners, Tasks: d.tasks, Comments: d.written,
		Workflows: quietWorkflows(t), Plan: plan.mock, Log: zap.NewNop(), Now: utc.Now,
		Repos: func(context.Context, bson.ObjectID) ([]string, error) {
			return []string{"acme/site", "acme/shop", "acme/site"}, nil
		},
	}
	epic := &taskmodel.Task{
		ID: bson.NewObjectID(), TenantID: "alice", Key: "DEMO-1", Title: "the epic", Status: taskmodel.StatusReview,
		StatusHistory: []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: now}},
	}
	return s, d, st, plan, epic
}

func TestEpicReviews_OneHostedCodexRunPerMove(t *testing.T) {
	s, d, st, plan, epic := epicSetup(t)
	ctx := tenant.Set(context.Background(), "alice")
	require.NoError(t, s.Start(ctx, epic, "bob"))
	r := st.run
	require.NotNil(t, r)
	assert.Equal(t, "bob", d.person, "on a machine of the person who moved it")
	assert.Equal(t, "bob", r.OwnerID)
	assert.Equal(t, model.CodexPipeline, r.Pipeline)
	assert.Equal(t, model.ModeAuto, r.Mode)
	assert.Equal(t, d.machines[2].ID, *r.PinnedRunnerID, "the machine seen last that can do it")
	assert.Equal(t, []string{"DEMO-2", "DEMO-3"}, r.ReviewTasks)
	assert.Equal(t, []string{"acme/site", "acme/shop"}, r.Repos, "every repo of the project, whatever the tags name")
	assert.Contains(t, r.TaskData, "Subtasks to judge:\n- DEMO-2 (review) part DEMO-2\n- DEMO-3 (done) part DEMO-3\n\nSubtasks you do not judge:\n")
	assert.Contains(t, r.TaskData, "DEMO-4 (todo) part DEMO-4: not handed over")
	assert.Contains(t, r.TaskData, "DEMO-5 (review) part DEMO-5: Codex worked on it")

	require.NoError(t, s.Start(ctx, epic, "bob"))
	assert.Same(t, r, st.run)
	assert.Equal(t, 1, plan.taken, "a repeat finds its run")

	again := *epic
	again.StatusHistory = append(again.StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusReview, ChangedAt: utc.Now().Add(time.Hour)})
	assert.NotEqual(t, epicRunID(epic.ID, lastMoveToReview(epic)), epicRunID(epic.ID, lastMoveToReview(&again)), "another move is another review")
}

// After a squash merge the commits of the report are on no default branch: the
// reviewer is told which commit holds the work.
func TestEpicReviews_NamesTheMergeOfASubtask(t *testing.T) {
	s, d, st, _, epic := epicSetup(t)
	d.merged = []deliverymodel.Delivery{{TaskID: d.subs[0].ID, PRs: []deliverymodel.PR{
		{Repo: "acme/shop", Number: 7, State: deliverymodel.PRMerged, MergeSHA: "e1"},
		{Repo: "acme/site", Number: 8, State: deliverymodel.PRMerged, MergeSHA: "e2"},
		{Repo: "acme/shop", Number: 9, State: deliverymodel.PRMerged, MergeSHA: "e3", Base: "release"},
		{Repo: "acme/shop", Number: 10, State: deliverymodel.PROpen},
	}}}
	require.NoError(t, s.Start(tenant.Set(context.Background(), "alice"), epic, "bob"))
	assert.Contains(t, st.run.TaskData, "- DEMO-2 (review) part DEMO-2; merged as e1 in acme/shop (pull request #7); merged as e2 in acme/site (pull request #8)\n- DEMO-3 (done) part DEMO-3\n")
}

func TestEpicReviews_NothingToStart(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	for name, change := range map[string]func(*EpicReviews, *epicDesk, *dayPlan, *taskmodel.Task){
		"no subtasks":           func(_ *EpicReviews, d *epicDesk, _ *dayPlan, _ *taskmodel.Task) { d.subs = nil },
		"only Codex's own work": func(_ *EpicReviews, d *epicDesk, _ *dayPlan, _ *taskmodel.Task) { d.subs = d.subs[2:] },
		"no machine that can":   func(_ *EpicReviews, d *epicDesk, _ *dayPlan, _ *taskmodel.Task) { d.machines = d.machines[:1] },
		"not in review any more": func(_ *EpicReviews, _ *epicDesk, _ *dayPlan, e *taskmodel.Task) {
			e.Status = taskmodel.StatusInProgress
		},
		"no runs left in the day": func(_ *EpicReviews, _ *epicDesk, p *dayPlan, _ *taskmodel.Task) {
			p.refuse = errx.Forbidden("none left")
		},
	} {
		s, d, st, plan, epic := epicSetup(t)
		change(s, d, plan, epic)
		require.NoError(t, s.Start(ctx, epic, "bob"), name)
		assert.Nil(t, st.run, name)
	}
}

// A hosted Codex session has no tools to claim with: only its run tells.
func TestEpicReviews_LeavesOutWhatAHostedCodexMade(t *testing.T) {
	s, d, st, _, epic := epicSetup(t)
	d.worked = []bson.ObjectID{d.subs[0].ID}
	require.NoError(t, s.Start(tenant.Set(context.Background(), "alice"), epic, "bob"))
	assert.Equal(t, []string{"DEMO-3"}, st.run.ReviewTasks)
}

func TestEpicReviews_WaitsForTheReviewBefore(t *testing.T) {
	s, _, st, plan, epic := epicSetup(t)
	st.create = runner.ErrRunLive
	require.ErrorIs(t, s.Start(tenant.Set(context.Background(), "alice"), epic, "bob"), runner.ErrRunLive, "tried again")
	assert.Equal(t, 1, plan.given)
}
