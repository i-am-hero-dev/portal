package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const reviewedSHA = "1a2b3c4d5e6f"

func commitSetup(tt *testing.T) (*CommitReviews, *epicDesk, *commitDesk, *dayPlan, *runner.CommitReviewStart) {
	tt.Helper()
	e, d, _, plan, t := epicSetup(tt)
	d.machines[1].Status.Pipelines = []string{model.CodexPipeline, model.CodexCommits, model.CodexBriefs}
	seen := e.Now().Add(-5 * time.Minute)
	d.machines[1].LastSeenAt = &seen
	st := newCommitDesk(tt)
	asked := reactionmocks.NewByTask(tt) // no review of the task was asked for automatically
	asked.EXPECT().ByTask(mock.Anything, t.ID).Return(nil, nil).Maybe()
	s := &CommitReviews{Runs: st.store, Machines: d.runners, Comments: d.written, Asked: asked, Worked: d.codex, Repos: e.Repos, Workflows: e.Workflows, Plan: plan.mock, Log: e.Log, Now: e.Now}
	return s, d, st, plan, &runner.CommitReviewStart{RunID: bson.NewObjectID(), ReviewID: bson.NewObjectID(), Task: t, SHA: reviewedSHA}
}

func TestCommitReviews_StartOnce(t *testing.T) {
	s, d, st, plan, in := commitSetup(t)
	in.Task.Status, in.Task.ProjectID = taskmodel.StatusDone, bson.NewObjectID()
	in.Brief, in.Measure = "measure S3", true
	ctx := actor.WithOwner(tenant.Set(t.Context(), "alice"), "bob")
	require.NoError(t, s.Start(ctx, in))
	r := st.run
	require.NotNil(t, r)
	assert.Equal(t, in.RunID, r.ID)
	assert.Equal(t, []string{"alice", "bob"}, []string{r.TenantID, r.OwnerID})
	assert.Equal(t, d.machines[1].ID, *r.PinnedRunnerID, "not one seen later that would get the prompt of an epic")
	assert.Equal(t, []string{"DEMO-1"}, r.ReviewTasks, "all its token may judge")
	job := r.CommitReview
	assert.True(t, job.Fresh, "built again at the lease")
	assert.Equal(t, job.Context+job.Tail+"\n", r.TaskData[:len(job.Context)+len(job.Tail)]+"\n", "the stored parts are the text of the start")
	job.Fresh, job.Context, job.Tail = false, "", ""
	assert.Equal(t, &model.CommitReview{ReviewID: in.ReviewID, ProjectID: in.Task.ProjectID, SHA: reviewedSHA, Brief: "measure S3", Measure: true, Round: 1}, job)
	assert.Equal(t, []string{"acme/site", "acme/shop"}, r.Repos)
	id, ours := model.CommitReviewerRun(model.CommitReviewer(r.ID))
	assert.True(t, ours)
	assert.Equal(t, r.ID, id)
	_, ours = model.CommitReviewerRun("codex-0199")
	assert.False(t, ours, "an open session")

	require.NoError(t, s.Start(ctx, in))
	assert.Same(t, r, st.run)
	assert.Equal(t, 1, plan.taken)
}

func TestCommitReviews_Refused(t *testing.T) {
	ended := func(t *taskmodel.Task, sha, state string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TaskID: t.ID, State: state, CommitReview: &model.CommitReview{SHA: sha}}
	}
	for name, c := range map[string]struct {
		change func(*CommitReviews, *epicDesk, *commitDesk, *dayPlan, *taskmodel.Task)
		want   string // "" = it starts
	}{
		"no machine that can": {func(_ *CommitReviews, d *epicDesk, _ *commitDesk, _ *dayPlan, _ *taskmodel.Task) {
			d.machines = d.machines[2:]
		}, "no computer of yours that is on"},
		"the machine is off": {func(_ *CommitReviews, d *epicDesk, _ *commitDesk, _ *dayPlan, _ *taskmodel.Task) {
			off := utc.Now().Add(-time.Hour)
			d.machines[1].LastSeenAt = &off
		}, "no computer of yours that is on"},
		"a hosted Codex made it": {func(_ *CommitReviews, d *epicDesk, _ *commitDesk, _ *dayPlan, t *taskmodel.Task) {
			d.worked = []bson.ObjectID{t.ID}
		}, "another model has to review it"},
		"an open Codex made it": {func(_ *CommitReviews, d *epicDesk, _ *commitDesk, _ *dayPlan, t *taskmodel.Task) {
			d.comments[t.ID] = []*taskmodel.Comment{{AuthorID: "tok", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, HolderID: "tok#codex-1"}}}
		}, "another model has to review it"},
		"twice without a verdict": {func(_ *CommitReviews, _ *epicDesk, st *commitDesk, _ *dayPlan, t *taskmodel.Task) {
			st.before = []*model.Run{ended(t, "1a2b3c4d5e6f", model.RunFailed), ended(t, "1a2b3c4", model.RunCleaned)}
		}, "gave no verdict on 1a2b3c4d"},
		"a verdict in between": {func(_ *CommitReviews, d *epicDesk, st *commitDesk, _ *dayPlan, t *taskmodel.Task) {
			st.before = []*model.Run{ended(t, "1a2b3c4d5e6f", model.RunFailed), ended(t, "1a2b3c4d5e6f", model.RunCleaned), ended(t, "1a2b3c4d5e6f", model.RunFailed)}
			d.comments[t.ID] = []*taskmodel.Comment{{AuthorID: "tok#" + model.CommitReviewer(st.before[1].ID), Review: &taskmodel.Review{}}}
		}, ""},
		"no repo": {func(s *CommitReviews, _ *epicDesk, _ *commitDesk, _ *dayPlan, _ *taskmodel.Task) {
			s.Repos = func(context.Context, bson.ObjectID) ([]string, error) { return nil, nil }
		}, "no confirmed repo"},
		"no runs left in the day": {func(_ *CommitReviews, _ *epicDesk, _ *commitDesk, p *dayPlan, _ *taskmodel.Task) {
			p.refuse = errx.Forbidden("none left")
		}, "none left"},
	} {
		s, d, st, plan, in := commitSetup(t)
		c.change(s, d, st, plan, in.Task)
		err := s.Start(tenant.Set(t.Context(), "alice"), in)
		if c.want == "" {
			require.NoError(t, err, name)
			continue
		}
		require.ErrorContains(t, err, c.want, name)
		assert.Nil(t, st.run, name)
	}
}

// One review that ended without a verdict allows another, two do not, by the full id of
// the commit and by a short one. Silent reviews of another task say nothing.
func TestCommitReviews_OneSilentRunAllowsAnother(t *testing.T) {
	const full, refusal = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d", "the last 2 hosted runs gave no verdict on 1a2b3c4d"
	s, d, st, _, in := commitSetup(t)
	ctx := tenant.Set(t.Context(), "alice")
	silent := func(task bson.ObjectID) {
		run := &model.Run{ID: bson.NewObjectID(), TaskID: task, State: model.RunFailed, CommitReview: &model.CommitReview{SHA: full}}
		st.before = append([]*model.Run{run}, st.before...)
	}
	other := bson.NewObjectID()
	silent(other)
	silent(other)
	silent(in.Task.ID)
	require.NoError(t, s.Ready(ctx, in.Task, full))
	silent(in.Task.ID)
	for _, sha := range []string{full, full[:12]} {
		require.ErrorContains(t, s.Ready(ctx, in.Task, sha), refusal, sha)
	}
	d.comments[in.Task.ID] = []*taskmodel.Comment{{AuthorID: "tok#" + model.CommitReviewer(st.before[0].ID), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}}
	silent(in.Task.ID)
	require.NoError(t, s.Ready(ctx, in.Task, full), "it had a verdict since, and one silent run after it")
}

// A runner from before the briefs would leave one out.
func TestCommitReviews_ABriefNeedsARunnerThatPassesItOn(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	d.machines[1].Status.Pipelines = []string{model.CodexPipeline, model.CodexCommits}
	in.Brief = "measure S3"
	ctx := tenant.Set(t.Context(), "alice")
	require.ErrorIs(t, s.Start(ctx, in), ErrNoBriefs)
	assert.Nil(t, st.run)
	in.Brief = ""
	require.NoError(t, s.Start(ctx, in))
}

// The session id of a review in progress can come from anybody: it must not end
// another run.
func TestCommitReviews_StopsOnlyTheRunOfTheReview(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	ctx := tenant.Set(t.Context(), "alice")
	require.NoError(t, s.Start(ctx, in))
	require.NoError(t, s.Stop(ctx, bson.NewObjectID(), in.RunID, "x"))
	assert.Equal(t, model.RunQueued, st.run.State, "started for another review")
	require.NoError(t, s.Stop(ctx, in.ReviewID, in.RunID, "x"))
	assert.Equal(t, model.RunCancelled, st.run.State)
	st.run = &model.Run{TenantID: "alice", ID: in.RunID, State: model.RunQueued}
	require.NoError(t, s.Stop(ctx, in.ReviewID, in.RunID, "x"))
	assert.Equal(t, model.RunQueued, st.run.State, "a run that works on a task")
}

func TestCommitReviewEnds_OnlyTheReviewWithoutAVerdict(t *testing.T) {
	review := bson.NewObjectID()
	hold := &taskmodel.ReviewHold{ID: review, SHA: reviewedSHA}
	for name, c := range map[string]struct {
		change func(*model.Run, *endDesk)
		says   int
		ends   bool
	}{
		"failed":                       {func(*model.Run, *endDesk) {}, 1, true},
		"told again":                   {func(r *model.Run, _ *endDesk) { r.CommitReview.NoVerdict = true }, 0, true},
		"its verdict ended the review": {func(_ *model.Run, d *endDesk) { d.task.ReviewHold = nil }, 0, false},
		"replaced by another":          {func(_ *model.Run, d *endDesk) { d.task.ReviewHold = &taskmodel.ReviewHold{ID: bson.NewObjectID()} }, 0, false},
		"still live":                   {func(r *model.Run, _ *endDesk) { r.State = model.RunRunning }, 0, false},
		"another kind of run":          {func(r *model.Run, _ *endDesk) { r.CommitReview = nil }, 0, false},
		"the task is gone":             {func(_ *model.Run, d *endDesk) { d.task = nil }, 0, false},
	} {
		st, d := newCommitDesk(t), newEndDesk(t, &taskmodel.Task{ID: bson.NewObjectID(), ReviewHold: hold})
		st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), State: model.RunFailed, Reason: "its computer went away", CommitReview: &model.CommitReview{ReviewID: review}}
		c.change(st.run, d)
		s := &CommitReviewEnds{Runs: st.store, Trail: d.trail, Written: writtenOn(t), Tasks: d.tasks, Reviews: d.reviews, Comment: d.comment}
		require.NoError(t, s.RunEnded(t.Context(), "alice", bson.NewObjectID()), name)
		require.Len(t, d.said, c.says, name)
		if c.says > 0 {
			assert.Contains(t, d.said[0], "gave no verdict: its computer went away", name)
			assert.False(t, st.markedAt.IsZero(), "%s: the orchestrator is told of it", name)
		}
		assert.Equal(t, c.ends, len(d.ended) == 1, name)
	}
}

func TestCommitReviews_ARoundAfterABackNamesItsPoints(t *testing.T) {
	const codex = "tok#codex-run-1"
	verdict := func(sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: codex, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha, Points: []taskmodel.ReviewPoint{
			{Likelihood: "now", Severity: "should", Where: "a.go:1", What: "P1\nin two lines", Fix: "test it"}, {Severity: "nit", What: "P2"},
		}}}
	}
	for name, c := range map[string]struct {
		sha  string
		want *model.EarlierBack
	}{
		"another commit":      {"ffffffff", &model.EarlierBack{SHA: "ffffffff", Points: []string{"[should] a.go:1: P1 in two lines -> test it", "[nit] P2"}}},
		"the same, shortened": {reviewedSHA[:8], nil},
		"the same, in full":   {reviewedSHA + "7a8b", nil},
	} {
		s, d, st, _, in := commitSetup(t)
		d.comments[in.Task.ID] = []*taskmodel.Comment{verdict(c.sha)}
		require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in), name)
		assert.Equal(t, c.want, st.run.CommitReview.Earlier, name)
	}
}
