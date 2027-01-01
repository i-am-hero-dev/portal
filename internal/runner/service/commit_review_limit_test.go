package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_AfterFourBacksADecisionComesFirst(t *testing.T) {
	s, d, st, plan, in := commitSetup(t)
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	d.machines[1].LastSeenAt = &now
	var asked []*taskmodel.Comment
	s.Decide = func(ctx context.Context, id, about bson.ObjectID, text string) (*taskmodel.Comment, error) {
		require.Equal(t, in.Task.ID, id)
		backs, _ := in.Task.LimitedBacks(d.comments[id], nil, now)
		require.Equal(t, backs[len(backs)-1].ID, about, "one question per back")
		by := actor.FromContext(ctx, "")
		c := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: by.ID, AuthorType: string(by.Type), AuthorName: by.Name, Body: text, CreatedAt: now}
		asked = append(asked, c)
		d.comments[id] = append(d.comments[id], c)
		return c, nil
	}
	back := func(n int, severity string) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "t#codex-run-1", CreatedAt: now.Add(time.Duration(n-60) * time.Minute), Review: &taskmodel.Review{
			Verdict: taskmodel.ReviewBack, SHA: fmt.Sprintf("aaaaaaa%d", n), Points: []taskmodel.ReviewPoint{{Severity: severity, What: fmt.Sprintf("point %d", n)}},
		}}
	}
	ctx := tenant.Set(t.Context(), "alice")
	d.comments = map[bson.ObjectID][]*taskmodel.Comment{in.Task.ID: {back(1, "should"), back(2, "should"), back(3, "should")}}
	require.NoError(t, s.Ready(ctx, in.Task, reviewedSHA), "the fourth round")

	d.comments[in.Task.ID] = append(d.comments[in.Task.ID], back(4, "should"))
	for range 2 {
		err := s.Ready(ctx, in.Task, reviewedSHA)
		var later *reaction.NotNow
		require.ErrorAs(t, err, &later, "the review of a tier waits, it is not over")
		var no *errx.Error
		require.ErrorAs(t, err, &no)
		assert.Equal(t, errx.KindConflict, no.Kind())
		require.Len(t, asked, 1, "asked once")
		assert.Contains(t, err.Error(), asked[0].ID.Hex())
	}
	require.Error(t, s.Start(ctx, in))
	assert.Nil(t, st.run)
	assert.Zero(t, plan.taken)
	require.ErrorContains(t, s.Ready(ctx, in.Task, reviewedSHA), "have Codex answer it")
	in.Task.PromptHolds = taskmodel.Prompts{asked[0].ID.Hex(): taskmodel.ModelCodex}
	require.ErrorContains(t, s.Ready(ctx, in.Task, reviewedSHA), "have a session of Claude answer it")
	in.Task.PromptHolds = taskmodel.Prompts{asked[0].ID.Hex(): ""}
	require.ErrorContains(t, s.Ready(ctx, in.Task, reviewedSHA), "a person holds the task on it")
	in.Task.PromptHolds = nil
	assert.Contains(t, asked[0].Body, "Accept it with follow-ups, or keep going?")
	assert.Contains(t, asked[0].Body, "- [should] point 4 (likelihood: not rated; new this round)\n")
	assert.NotContains(t, asked[0].Body, "point 3")
	assert.Contains(t, asked[0].Body, "Recommended: accept with follow-ups")
	require.Same(t, asked[0], taskmodel.OpenDecision(d.comments[in.Task.ID], nil, nil), "it waits for the other model")
	assert.Equal(t, taskmodel.ModelClaude, taskmodel.CommentModel(asked[0]), "a hosted Codex can answer it")

	yes, answered := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: "t#codex-run-2", AuthorType: "agent", Body: "Agree", CreatedAt: now.Add(time.Minute)}, now.Add(2*time.Minute)
	d.comments[in.Task.ID] = append(d.comments[in.Task.ID], yes)
	require.ErrorContains(t, s.Ready(ctx, in.Task, reviewedSHA), "record what was decided with ask_owner")
	in.Task.Questions = []taskmodel.Question{{Answer: "accept", AnsweredWith: taskmodel.AnswerAgreed, AnsweredAt: &answered, Positions: []taskmodel.Position{{CommentID: asked[0].ID.Hex()}, {CommentID: yes.ID.Hex()}}}}
	in.Task.PromptHolds = taskmodel.Prompts{asked[0].ID.Hex(): taskmodel.ModelCodex}
	require.ErrorContains(t, s.Ready(ctx, in.Task, reviewedSHA), "have a session of Claude answer it", "Codex agreed with itself")
	in.Task.PromptHolds = nil
	require.NoError(t, s.Start(ctx, in))
	require.NotNil(t, st.run)
	require.Len(t, st.run.CommitReview.Agreed, 1, "the review is told what was decided")

	next := back(62, taskmodel.SeverityBlocker)
	next.Review.Points[0].Unfixed = true
	d.comments[in.Task.ID] = append(d.comments[in.Task.ID], next)
	require.Error(t, s.Ready(ctx, in.Task, reviewedSHA))
	require.Len(t, asked, 2, "one decision allows one more round")
	assert.Contains(t, asked[1].Body, "Recommended: keep going")
}

// The runner finds the fix by the commits when their message does not name the task.
func TestEarlierBack_CommitsAndPointsSince(t *testing.T) {
	report := func(sha ...string) *taskmodel.Comment {
		r := &taskmodel.Report{State: taskmodel.ReportReadyForReview}
		for _, s := range sha {
			r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: s})
		}
		return &taskmodel.Comment{Report: r}
	}
	back := func(by, sha, what string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha, Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: "blocker", What: what}}}}
	}
	late := back("t#other", "ccccccc1", "late")
	late.Review.Late = true
	e := earlierBack(&taskmodel.Task{}, []*taskmodel.Comment{
		report("1111111"), back("t#other", "9999999", "old"), back("t#codex-1", "aaaaaaa1", "x"), report("1111111", "ABCDEF2"), report("3333333"), back("t#other", "ccccccc1", "y"), late,
	}, "bbbbbbb1")
	require.NotNil(t, e)
	assert.Equal(t, []string{"1111111", "abcdef2", "3333333"}, e.Commits, "the review after a hand-over may have ended without a verdict")
	assert.Equal(t, []string{"[blocker] x", "[blocker] y (of a later review, at commit ccccccc1)"}, e.Points, "the reviewer reads no other verdict")
}
