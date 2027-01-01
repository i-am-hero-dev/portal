package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
)

const rvModel = "claude-sonnet-5-6"

// rvHosted serves the rig with hosted reviews; byCodex says that Codex did a part of
// the work.
func rvHosted(v *rvRig, byCodex bool) *mocks.HostedReviews {
	h := mocks.NewHostedReviews(v.t)
	h.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(byCodex, nil).Maybe()
	v.serve(func(s *mcpserver.Server) { s.WithHostedReviews(h) })
	return h
}

// Codex worked on the task: a hosted Claude session reads it, for the owner and for an
// orchestrator run, with the brief and the model that was picked. A commit that has its
// verdict is read again only with again and a reason.
func TestStartReview_ClaudeReadsTheWorkOfCodex(t *testing.T) {
	for name, orchestrated := range map[string]bool{"the owner": false, "an orchestrator run": true} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			if orchestrated {
				v.rvByRun(&apitokenmodel.Token{RunID: "r1", RunRole: apitokenmodel.RoleOrchestrator, ProjectID: v.project.ID.Hex(), ProjectKey: "WORK", Scopes: []string{apitokenmodel.ScopeTasksDispatch}})
			}
			h := rvHosted(v, true)
			h.EXPECT().ReadyClaude(mock.Anything, mock.Anything, rvSHA).Return(rvModel, nil)
			var started *runner.CommitReviewStart
			h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *runner.CommitReviewStart) error {
				started = in
				return nil
			}).Twice()

			in := v.starts()
			args := rvStartArgs("claude", "")
			args["brief"] = "measure S3"
			out := v.must("start_review", args)
			assert.Contains(t, out, "a hosted Claude session reviews it: send no message")
			assert.Equal(t, []string{"Claude", rvModel, rvSHA, runnermodel.ClaudeReviewer(started.RunID)}, []string{in.Reviewer, in.Model, in.SHA, in.SessionID})
			assert.Equal(t, []string{"measure S3", rvModel, rvSHA}, []string{started.Brief, started.Model, started.SHA})
			assert.Equal(t, in.ID, started.ReviewID)

			v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, task.ErrAlreadyReviewed).Once()
			assert.Contains(t, v.refused("start_review", args), "reviewed already", "a brief alone is no reason")

			v.handoffs.EXPECT().RefusingVerdict(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, nil).Once()
			in = v.starts()
			args["again"], args["reason"] = true, "the 24 hours are over"
			v.must("start_review", args)
			assert.Equal(t, "the 24 hours are over", in.Again)
			assert.Equal(t, "measure S3", started.Brief)
		})
	}
}

// The review in progress goes on: nothing is started or stopped beside it.
func TestStartReview_ClaudeWaitsForTheReviewInProgress(t *testing.T) {
	v := newRVRig(t)
	v.held(rvSHA)
	h := rvHosted(v, true)
	h.EXPECT().ReadyClaude(mock.Anything, mock.Anything, rvSHA).Return(rvModel, nil).Once()
	v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, task.ErrReviewInProgress).Once()
	assert.Contains(t, v.refused("start_review", rvStartArgs("claude", "")), "already being reviewed")
}

// A hosted review that cannot be started leaves nothing behind and no other model takes
// its place; work that Codex did nothing on is for a sub-agent of the caller.
func TestStartReview_ClaudeRefusedLeavesNothing(t *testing.T) {
	why := errx.Conflict("told why")
	t.Run("nobody can", func(t *testing.T) {
		v := newRVRig(t)
		rvHosted(v, true).EXPECT().ReadyClaude(mock.Anything, mock.Anything, rvSHA).Return("", why).Once()
		assert.Contains(t, v.refused("start_review", rvStartArgs("claude", "")), "told why")
	})
	t.Run("it cannot start", func(t *testing.T) {
		v := newRVRig(t)
		h := rvHosted(v, true)
		h.EXPECT().ReadyClaude(mock.Anything, mock.Anything, rvSHA).Return(rvModel, nil).Once()
		h.EXPECT().Start(mock.Anything, mock.Anything).Return(why).Once()
		in := v.starts()
		v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), mock.MatchedBy(func(id string) bool { return id == in.ID.Hex() })).Return(nil).Once()
		assert.Contains(t, v.refused("start_review", rvStartArgs("claude", "")), "told why")
		assert.Equal(t, rvModel, in.Model, "no Codex in its place")
	})
	t.Run("asked of Codex", func(t *testing.T) {
		v := newRVRig(t)
		rvHosted(v, true).EXPECT().Ready(mock.Anything, mock.Anything, rvSHA).Return(why).Once()
		assert.Contains(t, v.refused("start_review", rvStartArgs("Codex", "")), "told why")
	})
	t.Run("not the work of Codex", func(t *testing.T) {
		v := newRVRig(t)
		rvHosted(v, false)
		in := v.starts()
		v.must("start_review", rvStartArgs("claude", ""))
		assert.Equal(t, "claude", in.Reviewer)
		assert.Empty(t, in.SessionID)
	})
}
