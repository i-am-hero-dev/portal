package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/tasktier"
)

// A hosted Claude session answers the check by its token: the record is settled under
// the name of the run, whatever session_id and review_id the call gives.
func TestAHostedClaudeReviewerAnswersTheCheck(t *testing.T) {
	for _, verdict := range []string{"ok", "back"} {
		t.Run(verdict, func(t *testing.T) {
			v := newRVRig(t)
			rec, id := v.rvRecord(tasktier.HoldsBoth)
			run := rec.Attempts[0].RunID
			session := runnermodel.ClaudeReviewer(run)
			rec.Review, rec.Attempts[0].Session = tasktier.ReviewCheck, session
			v.caller.ID = "run"
			v.rvByRun(&apitokenmodel.Token{
				RunID: run.Hex(), RunRole: apitokenmodel.RoleReviewer, TaskKey: "WORK-1",
				ReviewKeys: []string{"WORK-1"}, ReviewID: id, ReviewSession: session,
			})
			v.settles(v.asked(rec), rec, verdict, nil)
			stored := v.stores()
			v.leaves(rec, false)
			args := v.verdict("", verdict)
			args["sha"], args["session_id"], args["review_id"] = rvSHA, "codex-somebody", "6b3500000000000000000001"
			v.serve().must("review_task", args)
			assert.Equal(t, "run#"+session, stored.author)
			assert.False(t, stored.review.ReviewerUnknown)
		})
	}
}

// The prompt of a hosted run asks for the commit it read, and its verdict is not taken
// without it or with another one.
func TestCommitReview_AHostedVerdictNamesItsCommit(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.rvByRun(&apitokenmodel.Token{
		RunID: "6b3500000000000000000001", RunRole: apitokenmodel.RoleReviewer, TaskKey: "WORK-1",
		ReviewKeys: []string{"WORK-1"}, ReviewID: id,
	})
	v.serve()
	args := v.verdict("", "back")
	other := strings.Repeat("d", 40)
	for sha, why := range map[string]string{"-": "git rev-parse HEAD", "": "git rev-parse HEAD", " \t": "git rev-parse HEAD", other: "asks for the commit " + rvSHA} {
		if args["sha"] = sha; sha == "-" {
			delete(args, "sha")
		}
		assert.Contains(t, v.refused("review_task", args), why, sha)
	}
	stored := v.stores()
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, mock.Anything).Return(nil).Once()
	v.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, mock.Anything, rvSHA).Return(nil).Once()
	v.sentBack()
	args["sha"] = rvSHA
	v.must("review_task", args)
	assert.Equal(t, "back", stored.review.Verdict)
}
