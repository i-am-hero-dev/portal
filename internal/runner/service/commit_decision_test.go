package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_AnswersADecision(t *testing.T) {
	asked := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: "tok#s1", AuthorName: "claude", Body: "A or B? I take A."}
	before := func(t *taskmodel.Task, state string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TaskID: t.ID, State: state, CommitReview: &model.CommitReview{Decision: asked.ID}}
	}
	for name, c := range map[string]struct {
		change func(*epicDesk, *commitDesk, *taskmodel.Task, *taskmodel.Comment)
		want   error
		text   string
	}{
		"it starts": {change: func(*epicDesk, *commitDesk, *taskmodel.Task, *taskmodel.Comment) {}},
		"Codex worked on the task": {change: func(d *epicDesk, _ *commitDesk, t *taskmodel.Task, _ *taskmodel.Comment) {
			d.worked = []bson.ObjectID{t.ID}
		}},
		"Codex wrote the comment": {change: func(_ *epicDesk, _ *commitDesk, _ *taskmodel.Task, c *taskmodel.Comment) {
			c.AuthorID = "tok#codex-1"
		}, want: ErrCodexDecision},
		"Codex holds on a prompt of iamhero": {change: func(_ *epicDesk, _ *commitDesk, t *taskmodel.Task, c *taskmodel.Comment) {
			c.AuthorID = taskmodel.ReviewLimitAuthor
			t.PromptHolds = taskmodel.Prompts{c.ID.Hex(): taskmodel.ModelCodex}
		}, want: ErrCodexDecision},
		"an old runner": {change: func(d *epicDesk, _ *commitDesk, _ *taskmodel.Task, _ *taskmodel.Comment) {
			d.machines[1].Status.Pipelines = []string{model.CodexPipeline, model.CodexCommits, model.CodexBriefs}
		}, want: ErrNoDecisionHost},
		"answered": {change: func(d *epicDesk, st *commitDesk, t *taskmodel.Task, _ *taskmodel.Comment) {
			st.before = []*model.Run{before(t, model.RunCleaned)}
			d.comments[t.ID] = []*taskmodel.Comment{{Type: taskmodel.CommentDecision, AuthorID: "tok#" + model.CommitReviewer(st.before[0].ID)}}
		}, want: ErrDecisionDone},
		"twice silent": {change: func(_ *epicDesk, st *commitDesk, t *taskmodel.Task, _ *taskmodel.Comment) {
			st.before = []*model.Run{before(t, model.RunFailed), before(t, model.RunCleaned)}
		}, text: "gave no answer to this comment"},
	} {
		s, d, st, _, in := commitSetup(t)
		d.machines[1].Status.Pipelines = append(d.machines[1].Status.Pipelines, model.CodexDecisions)
		mine := *asked
		in.SHA, in.ReviewID, in.Decision = "", bson.NilObjectID, &mine
		c.change(d, st, in.Task, in.Decision)
		err := s.Start(tenant.Set(t.Context(), "alice"), in)
		if c.want != nil || c.text != "" {
			require.ErrorContains(t, err, c.text, name)
			if c.want != nil {
				require.ErrorIs(t, err, c.want, name)
			}
			assert.Nil(t, st.run, name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, &model.CommitReview{ReviewID: asked.ID, ProjectID: in.Task.ProjectID, Decision: asked.ID}, st.run.CommitReview, name)
		assert.Contains(t, st.run.TaskData, "The decision comment "+asked.ID.Hex()+", as it was when this session was asked for\nA or B? I take A.")
		assert.Equal(t, model.CommitLane(asked.ID), st.run.Lane, "one at a time for a comment")
	}
}

// A decision run has no commit: its silence says nothing about any.
func TestCommitReviews_ASilentDecisionBlocksNoReview(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	for range 2 {
		st.before = append(st.before, &model.Run{ID: bson.NewObjectID(), TaskID: in.Task.ID, State: model.RunFailed, CommitReview: &model.CommitReview{Decision: bson.NewObjectID()}})
	}
	require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in))
}

// writtenOn are the comments of the task of an ended review.
func writtenOn(t *testing.T, comments ...*taskmodel.Comment) *taskmocks.CommentStorage {
	t.Helper()
	m := taskmocks.NewCommentStorage(t)
	m.EXPECT().FindByTaskID(mock.Anything, mock.Anything).Return(comments, nil).Maybe()
	return m
}

func TestCommitReviewEnds_SaysThatADecisionHasNoAnswer(t *testing.T) {
	for _, answered := range []bool{false, true} {
		ended := &taskmodel.Task{ID: bson.NewObjectID()}
		st, d := newCommitDesk(t), newEndDesk(t, ended)
		st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), TaskID: ended.ID, State: model.RunFailed, Reason: "its computer went away", CommitReview: &model.CommitReview{Decision: bson.NewObjectID()}}
		var w []*taskmodel.Comment
		if answered {
			w = []*taskmodel.Comment{{Type: taskmodel.CommentDecision, AuthorID: "tok#" + model.CommitReviewer(st.run.ID)}}
		}
		s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t, w...), Comment: d.comment}
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
		assert.Empty(t, d.ended)
		if answered {
			assert.Empty(t, d.said)
			continue
		}
		require.Len(t, d.said, 1)
		assert.Contains(t, d.said[0], "its computer went away. Another one can start.")
		st.run.CommitReview.NoVerdict = true
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
		assert.Len(t, d.said, 1, "once")

		again := *st.run
		again.ID, again.CommitReview = bson.NewObjectID(), &model.CommitReview{Decision: st.run.CommitReview.Decision}
		st.run = &again
		first := &model.Run{ID: bson.NewObjectID(), TaskID: ended.ID, State: model.RunCleaned, CommitReview: &model.CommitReview{Decision: st.run.CommitReview.Decision}}
		st.before = []*model.Run{st.run, first}
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
		assert.Contains(t, d.said[1], "No other one starts for this comment", "the second silent one is the last")
	}
}

// The end is marked with a time, which tells the orchestrator, and only once.
func TestCommitReviewEnds_ADecisionRoundIsMarkedOnce(t *testing.T) {
	ended := &taskmodel.Task{ID: bson.NewObjectID()}
	st, d := newCommitDesk(t), newEndDesk(t, ended)
	st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), TaskID: ended.ID, State: model.RunFailed, CommitReview: &model.CommitReview{Decision: bson.NewObjectID()}}
	s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t), Comment: d.comment}
	st.fail = errors.New("mongo is away")
	require.Error(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Equal(t, 1, st.marked)
	assert.False(t, st.markedAt.IsZero(), "the orchestrator is told by this time")
}
