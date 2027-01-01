package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// hostedRig is a hand rig on a server that can start reviewers itself; WORK-1 is in review.
func hostedRig(t *testing.T) (*handRig, *mocks.HostedReviews) {
	t.Helper()
	h := newHandRig(t)
	h.work.Status = taskmodel.StatusReview
	return h, mocks.NewHostedReviews(t)
}

func (h *handRig) withHosted(hosted *mocks.HostedReviews) {
	h.serve(func(s *mcpserver.Server) { s.WithHostedReviews(hosted) })
}

// startsHold has the next review stored on WORK-1 as the tool asked for it.
func (h *handRig) startsHold() {
	h.hands.EXPECT().StartReview(mock.Anything, h.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.ReviewStartInput) (*taskmodel.ReviewHold, error) {
		hold := underReview(in.SHA, in.Reviewer)
		hold.SessionID = in.SessionID
		h.work.ReviewHold = hold
		return hold, nil
	}).Once()
}

// asReviewRun makes the next calls come from the hosted session that in was started for.
func (h *handRig) asReviewRun(in *runner.CommitReviewStart, answers string, role string, scopes []string) {
	h.as = func(ctx context.Context) context.Context {
		return tokenhandlers.WithToken(ctx, &apitokenmodel.Token{
			RunID: in.RunID.Hex(), RunRole: apitokenmodel.RoleReviewer, TaskID: h.work.ID.Hex(), TaskKey: h.work.Key, ProjectID: h.project.ID.Hex(),
			Role: role, Scopes: scopes, ReviewKeys: []string{h.work.Key}, ReviewID: answers, Answers: role != "",
		})
	}
}

// The hosted reviewer passes no id, or a wrong one: its token says which review it answers.
// The verdict ends that review and is about its commit.
func TestMCP_CommitReview_FromStartToVerdict(t *testing.T) {
	for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
		t.Run(verdict, func(t *testing.T) {
			h, hosted := hostedRig(t)
			var in *runner.CommitReviewStart
			hosted.EXPECT().Ready(mock.Anything, mock.Anything, handSHA).Return(nil).Once()
			hosted.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(false, nil).Maybe()
			h.startsHold()
			hosted.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, s *runner.CommitReviewStart) error { in = s; return nil }).Once()
			h.withHosted(hosted)

			out := h.must("start_review", map[string]any{"task_key": "WORK-1", "sha": strings.ToUpper(handSHA), "reviewer": "codex", "brief": " answer S3 "})
			assert.Contains(t, out, "send no message")
			require.NotNil(t, in)
			hold := h.work.ReviewHold
			assert.Equal(t, in.ReviewID, hold.ID)
			assert.Equal(t, runnermodel.CommitReviewer(in.RunID), hold.SessionID)
			assert.Equal(t, handSHA, in.SHA)
			assert.Equal(t, "answer S3", in.Brief)

			h.asReviewRun(in, hold.ID.Hex(), "", []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite})
			c := h.keepsReview(h.work, func(v *taskmodel.Review) bool {
				for _, p := range v.Points {
					if !p.Unfixed {
						return false
					}
				}
				return v.Verdict == verdict && !v.ReviewerUnknown
			})
			// A release counts the verdict as one of a Codex session by the author of the comment.
			h.hands.EXPECT().AnswerReview(mock.MatchedBy(func(ctx context.Context) bool {
				return strings.Contains(actor.FromContext(ctx, "").ID, "#codex-run-"+in.RunID.Hex())
			}), h.work.ID.Hex(), hold.ID.Hex(), c.ID).Return(nil).Once()
			h.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, c.ID, handSHA).Return(nil).Once()
			hosted.EXPECT().VerdictCode(mock.Anything, in.RunID).Return("", nil).Once() // an older runner gives none
			hosted.EXPECT().ChangedFiles(mock.Anything, in.RunID).Return(nil, nil).Maybe()
			status := taskmodel.StatusReview
			args := map[string]any{"task_key": "WORK-1", "verdict": verdict, "summary": "read it", "checked": []string{"a1b2c3d4"}, "sha": in.SHA, "review_id": bson.NewObjectID().Hex(), "session_id": "codex-somebody"}
			if verdict == taskmodel.ReviewBack {
				args["points"] = []map[string]any{{"likelihood": "now", "severity": "blocker", "what": "the empty name is accepted", "unfixed": true}}
				status = taskmodel.StatusInProgress
				h.updates(h.work, anyUpdate, func() { h.work.Status = status })
			}
			assert.Contains(t, h.must("review_task", args), `"status":"`+status+`"`)
		})
	}
}

// iamhero starts a reviewer only for Codex without a session, stops it when its review is
// ended, and leaves no review behind when it refuses one.
func TestMCP_CommitReview_StartedOnlyWithoutASession(t *testing.T) {
	h, hosted := hostedRig(t)
	hosted.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	h.withHosted(hosted)
	start := func(reviewer string) map[string]any {
		return map[string]any{"task_key": "WORK-1", "sha": handSHA, "reviewer": reviewer}
	}
	end := func() {
		id := h.work.ReviewHold.ID.Hex()
		h.hands.EXPECT().EndReview(mock.Anything, h.work.ID.Hex(), id).Return(nil).Once()
		h.must("end_review", map[string]any{"task_key": "WORK-1", "review_id": id})
		h.work.ReviewHold = nil
	}

	h.startsHold()
	h.must("start_review", start("Opus")) // a sub-agent of the caller: nothing is started or stopped
	end()

	var in *runner.CommitReviewStart
	hosted.EXPECT().Ready(mock.Anything, mock.Anything, handSHA).Return(nil).Once()
	h.startsHold()
	hosted.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, s *runner.CommitReviewStart) error { in = s; return nil }).Once()
	h.must("start_review", start("Codex"))
	hosted.EXPECT().Stop(mock.Anything, h.work.ReviewHold.ID, in.RunID, mock.Anything).Return(nil).Once() // nobody waits for it any more
	end()

	madeUp := start("x")
	madeUp["session_id"] = runnermodel.CommitReviewer(bson.NewObjectID())
	assert.Contains(t, h.refused("start_review", madeUp), "names a hosted review")

	// A brief that nobody gets starts no review.
	for want, args := range map[string]map[string]any{
		"only a hosted review": {"session_id": "s-codex", "brief": "answer S3"},
		"over 4000 characters": {"brief": strings.Repeat("x", 4001)},
	} {
		args["task_key"], args["sha"], args["reviewer"] = "WORK-1", handSHA, "Codex"
		assert.Contains(t, h.refused("start_review", args), want)
	}

	// A refusal leaves no review behind, before the record is made or after it.
	hosted.EXPECT().Ready(mock.Anything, mock.Anything, handSHA).Return(errx.Conflict("no computer hosts it")).Once()
	assert.Contains(t, h.refused("start_review", start("Codex")), "no computer hosts it")

	hosted.EXPECT().Ready(mock.Anything, mock.Anything, handSHA).Return(nil).Once()
	h.startsHold()
	hosted.EXPECT().Start(mock.Anything, mock.Anything).Return(errx.Conflict("no computer hosts it")).Once()
	h.hands.EXPECT().EndReview(mock.Anything, h.work.ID.Hex(), mock.MatchedBy(func(id string) bool { return id == h.work.ReviewHold.ID.Hex() })).Return(nil).Once()
	assert.Contains(t, h.refused("start_review", start("Codex")), "no computer hosts it")
}

// A decision is answered by a hosted session, while a review of the task may go on, and the
// answer moves nothing.
func TestMCP_Decision_AnsweredByAHostedSession(t *testing.T) {
	h, hosted := hostedRig(t)
	note := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: h.work.ID, Type: taskmodel.CommentNote, Body: "a note"}
	asked := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: h.work.ID, Type: taskmodel.CommentDecision, Body: "Keep the old prices. Recommended."}
	h.comments.CommentService.ExpectedCalls = nil
	h.comments.CommentService.EXPECT().ListByTask(mock.Anything, h.work.ID.Hex()).Return([]*taskmodel.Comment{note, asked}, nil)
	h.withHosted(hosted)
	start := func(args map[string]any) map[string]any {
		args["task_key"], args["reviewer"] = "WORK-1", "Codex"
		return args
	}
	for want, args := range map[string]map[string]any{
		"names no comment of type decision": {"kind": "decision", "comment_id": note.ID.Hex()},
		"takes only comment_id":             {"kind": "decision", "comment_id": asked.ID.Hex(), "sha": "a1b2c3d4"},
		"kind is review, decision or task":  {"kind": "vote", "comment_id": asked.ID.Hex()},
		"goes with kind decision":           {"sha": "a1b2c3d4", "comment_id": asked.ID.Hex()},
	} {
		assert.Contains(t, h.refused("start_review", start(args)), want)
	}

	var in *runner.CommitReviewStart
	hosted.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, s *runner.CommitReviewStart) error { in = s; return nil }).Once()
	h.must("start_review", start(map[string]any{"kind": "decision", "comment_id": asked.ID.Hex()}))
	assert.Equal(t, asked.ID, in.Decision.ID)

	h.asReviewRun(in, asked.ID.Hex(), apitokenmodel.KeyTechnicalLead, apitokenmodel.RoleScopes(apitokenmodel.KeyTechnicalLead))
	h.comments.CommentService.EXPECT().CreateTyped(mock.MatchedBy(func(ctx context.Context) bool {
		return strings.HasSuffix(actor.FromContext(ctx, "").ID, "#"+runnermodel.CommitReviewer(in.RunID))
	}), h.work.ID.Hex(), "Agree. Nothing is lost.", taskmodel.CommentDecision).
		Return(&taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision}, nil).Once()
	h.must("comment_task", map[string]any{"task_key": "WORK-1", "type": "decision", "body": "Agree. Nothing is lost."})
	h.refused("comment_task", map[string]any{"task_key": "WORK-1", "body": "a note"})
}
