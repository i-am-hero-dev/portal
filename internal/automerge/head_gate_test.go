package automerge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	releasemocks "iamhero.dev/internal/release/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

const (
	codexSession  = "tok#codex-0199"
	claudeSession = "tok#4711"
)

func (v *verdictList) add(verdict, sha, by string, kind actor.Type) *taskmodel.Comment {
	c := &taskmodel.Comment{
		ID: bson.NewObjectID(), AuthorID: by, AuthorType: string(kind), CreatedAt: time.Date(2026, 12, 1, 9, len(v.list), 0, 0, time.UTC),
		Review: &taskmodel.Review{Verdict: verdict, SHA: sha},
	}
	v.list = append(v.list, c)
	return c
}

func (v *verdictList) Missing(_ context.Context, t *taskmodel.Task, _, _ string, c *taskmodel.Comment) (string, error) {
	if c.AuthorID == v.sameModel {
		return "the ok of " + t.Key + " is of the author's model", nil
	}
	return "", nil
}

// nothingAsked is a project where neither the settings nor a tier ask for a review.
type nothingAsked struct{ everyHandOver }

func (nothingAsked) ReviewEvery(context.Context, bson.ObjectID) (bool, error) { return false, nil }

// headGate reads these asked reviews, of each of these tasks.
func headGate(t *testing.T, said *verdictList, records []reaction.Record, tasks ...bson.ObjectID) *HeadGate {
	t.Helper()
	head, asked := reactionmocks.NewSeatRecords(t), reactionmocks.NewAskedRecords(t)
	for _, id := range tasks {
		head.EXPECT().ByTask(mock.Anything, id).Return(records, nil).Maybe()
		asked.EXPECT().ByTask(mock.Anything, id).Return(records, nil).Maybe()
	}
	return &HeadGate{Verdicts: said.store, Records: head, Models: said, Asked: &reaction.Gate{Records: asked, Plan: &reaction.Planner{Settings: nothingAsked{}, Tiers: nothingAsked{}}}}
}

// Nobody asks for a review by a setting here. The checks are green all the time:
// only what the reviews say changes.
func TestHeadGate_OnlyACountingOKOnTheHeadMerges(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	unknown := func(v *verdictList) { v.add(ok, sha1, "tok", actor.TypeAgent).Review.ReviewerUnknown = true }
	for name, tc := range map[string]struct {
		said func(v *verdictList)
		want Action
		why  string
	}{
		"green checks, no review":      {func(*verdictList) {}, ActionWait, "no review of HERO-9"},
		"ok":                           {func(v *verdictList) { v.add(ok, sha1, codexSession, actor.TypeAgent) }, ActionMerge, ""},
		"ok, the commit written short": {func(v *verdictList) { v.add(ok, sha1[:8], codexSession, actor.TypeAgent) }, ActionWait, "only the first digits"},
		"ok on another commit that begins the same": {func(v *verdictList) { v.add(ok, sha1[:8]+sha2[8:], codexSession, actor.TypeAgent) }, ActionWait, "no review of HERO-9"},
		"ok of a person":           {func(v *verdictList) { v.add(ok, sha1, "alice", actor.TypeUser) }, ActionMerge, ""},
		"ok on an old head":        {func(v *verdictList) { v.add(ok, sha2, codexSession, actor.TypeAgent) }, ActionWait, "no review of HERO-9"},
		"ok about no commit":       {func(v *verdictList) { v.add(ok, "", codexSession, actor.TypeAgent) }, ActionWait, "names no commit"},
		"ok of an unknown session": {unknown, ActionWait, "does not know which session"},
		"ok of the author's model": {func(v *verdictList) { v.add(ok, sha1, claudeSession, actor.TypeAgent) }, ActionWait, "author's model"},
		"the author's model after an ok": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, claudeSession, actor.TypeAgent)
		}, ActionMerge, ""},
		"back after the ok": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, sha1, claudeSession, actor.TypeAgent)
		}, ActionBlock, "sent it back"},
		"back about no commit after the ok": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, "", claudeSession, actor.TypeAgent)
		}, ActionBlock, "names no commit: another ok is needed"},
		"late back of a review that was over": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, "", claudeSession, actor.TypeAgent).Review.Late = true
		}, ActionMerge, ""},
		"back on another pull request after the ok": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, sha2, claudeSession, actor.TypeAgent)
		}, ActionMerge, ""},
		"back on another, only an ok of the author's model": {func(v *verdictList) {
			v.add(ok, sha1, claudeSession, actor.TypeAgent)
			v.add(back, sha2, codexSession, actor.TypeAgent)
		}, ActionWait, "author's model"},
		"the ok on the head is taken back": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, "", codexSession, actor.TypeAgent).Review.TakesBack = sha1[:8]
		}, ActionBlock, "took the ok on"},
		"the ok on an earlier head is taken back": {func(v *verdictList) {
			v.add(ok, sha2, claudeSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, "", claudeSession, actor.TypeAgent).Review.TakesBack = sha2
		}, ActionMerge, ""},
		"ok after a back about no commit": {func(v *verdictList) {
			v.add(back, "", claudeSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge, ""},
		"back of an unknown session": {func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(back, sha1, "tok", actor.TypeAgent).Review.ReviewerUnknown = true
		}, ActionBlock, "sent it back"},
		"ok after the back": {func(v *verdictList) {
			v.add(back, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge, ""},
		"a fix of what was sent back": {func(v *verdictList) {
			v.add(back, sha2, codexSession, actor.TypeAgent)
			v.add(ok, sha1, codexSession, actor.TypeAgent)
		}, ActionMerge, ""},
		"sent back, the fix has no review": {func(v *verdictList) {
			v.add(back, sha2, codexSession, actor.TypeAgent)
		}, ActionWait, "about another one"},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, claudeSession)
			tc.said(said)
			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			got := w.run(t)
			assert.Equal(t, tc.want, got.Action, got.Reason)
			assert.Contains(t, got.Reason, tc.why)
			assert.Equal(t, tc.want == ActionMerge, len(w.gh.repo.merges) == 1)
		})
	}
}

// A review that iamhero asked for ended without an ok; another reviewer gave it.
func TestHeadGate_AnOKAnswersAnEndedReview(t *testing.T) {
	before, after := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		state, kind, by string
		ended           time.Time
		want            Action
	}{
		"nobody could, then an ok":       {reaction.StateFailed, tasktier.ReviewCheck, claudeSession, before, ActionMerge},
		"sent back, then an ok":          {reaction.StateBack, tasktier.ReviewCheck, codexSession, before, ActionMerge},
		"an ok, then nobody could":       {reaction.StateExpired, tasktier.ReviewCheck, codexSession, after, ActionMerge},
		"an ok, then sent back":          {reaction.StateBack, tasktier.ReviewCheck, codexSession, after, ActionBlock},
		"nobody read it for security":    {reaction.StateExpired, tasktier.ReviewSecurity, codexSession, after, ActionBlock},
		"advice, back after the ok":      {reaction.StateBack, "", codexSession, after, ActionBlock},
		"advice, back before the ok":     {reaction.StateBack, "", codexSession, before, ActionMerge},
		"it still goes on":               {reaction.StateRequested, tasktier.ReviewCheck, codexSession, before, ActionWait},
		"Codex is asked for, Claude ok":  {reaction.StateExpired, tasktier.ReviewCodex, claudeSession, before, ActionBlock},
		"Codex is asked for, Codex says": {reaction.StateExpired, tasktier.ReviewCodex, codexSession, before, ActionMerge},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			said.add(taskmodel.ReviewOK, sha1, tc.by, actor.TypeAgent)
			holds := tasktier.HoldsBoth
			if tc.kind == "" {
				tc.kind, holds = tasktier.ReviewCheck, tasktier.HoldsNone
			}
			w.act.Reviews = headGate(t, said, []reaction.Record{{Repo: "alice/portal", SHA: sha1, Review: tc.kind, Holds: holds, State: tc.state, EndedAt: &tc.ended}}, w.tasks.task.ID)
			assert.Equal(t, tc.want, w.run(t).Action)
		})
	}
}

func TestActivity_WithoutAReviewGateNothingMerges(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.act.Reviews = nil
	assert.Equal(t, ActionBlock, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
}

func TestOpenPRs_JudgesTheTasksOwnOpenOnes(t *testing.T) {
	pr := func(n int, branch, state string) model.PR {
		return model.PR{Repo: "Acme/App", Number: n, Branch: branch, State: state, HeadSHA: strings.Repeat("a", 39) + string(rune('0'+n))}
	}
	one, two := bson.NewObjectID(), bson.NewObjectID()
	recs := []model.Delivery{
		{TaskID: one, TaskKey: "DEMO-1", PRs: []model.PR{pr(1, "hero/DEMO-1", model.PRMerged), pr(2, "hero/DEMO-1", model.PROpen), pr(3, "hero/DEMO-2", model.PROpen)}},
		{TaskID: two, TaskKey: "DEMO-2", PRs: []model.PR{pr(3, "hero/DEMO-2", model.PROpen)}},
	}
	ctx, start, none, project := tenant.Set(t.Context(), "alice"), &woken{}, bson.NewObjectID(), bson.NewObjectID()
	store := releasemocks.NewDeliveries(t)
	store.EXPECT().Find(ofTenant("alice"), one).Return(&recs[0], nil).Once()
	store.EXPECT().Find(ofTenant("alice"), none).Return(nil, delivery.ErrNotFound).Once()
	store.EXPECT().WithOpenPRs(ofTenant("alice"), project).Return(recs, nil).Once()
	o := &OpenPRs{Records: store, Start: start}
	assert.NoError(t, o.Task(ctx, one))
	assert.NoError(t, o.Task(ctx, none), "a task without a record")
	assert.Equal(t, []delivery.AutoMergeRequest{{TenantID: "alice", TaskID: one, TaskKey: "DEMO-1", Repo: "acme/app", PR: 2, SHA: recs[0].PRs[1].HeadSHA}}, start.reqs)

	start.reqs, start.fail = nil, 2
	assert.ErrorContains(t, o.Project(ctx, project), "judge PR #2 of DEMO-1")
	assert.Len(t, start.reqs, 2, "one that fails does not stop the other")
}

// The task waits for a review exactly as long as the gate waits for an ok.
func TestHeadGate_AnOKThatDoesNotCountLeavesTheTaskWaiting(t *testing.T) {
	for name, running := range map[string]bool{"green checks": false, "the checks still run": true} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, claudeSession)
			if running {
				w.gh.repo.checks[0].Status = "in_progress"
			}
			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			accepted := func() bool { return taskmodel.OKStandsOn(said.list, []string{sha1}) }
			said.add(taskmodel.ReviewOK, sha1, claudeSession, actor.TypeAgent)
			assert.Equal(t, ActionWait, w.run(t).Action)
			assert.False(t, accepted(), "an ok of the author's model")

			said.sameModel = "" // the models of the work are known now
			w.run(t)
			assert.True(t, accepted(), "it is a second opinion after all")

			said.sameModel = claudeSession
			said.list = said.list[:1]
			said.list[0].Review.NoSecondOpinion = true
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
			w.run(t)
			assert.True(t, accepted(), "another model said ok")
		})
	}
}
