package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// The merge gate reads the stored verdict, so it is asked after the verdict of the current
// review is stored; a verdict of a review that was replaced judges nothing.
func TestMCP_ReviewTaskJudgesThePullRequestAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		verdict  string
		replaced bool
		fails    bool
	}{
		"ok":                {verdict: taskmodel.ReviewOK},
		"back":              {verdict: taskmodel.ReviewBack},
		"the gate is away":  {verdict: taskmodel.ReviewOK, fails: true},
		"a replaced review": {verdict: taskmodel.ReviewOK, replaced: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandRig(t)
			merges := mocks.NewMerges(t)
			h.work.Status = taskmodel.StatusReview
			hold := underReview(handSHA, "Codex")
			h.work.ReviewHold = hold
			id := hold.ID
			if tc.replaced {
				id = bson.NewObjectID()
				h.work.StartedReviews = []taskmodel.StartedReview{{ID: id, SHA: handSHA}}
			}
			args := map[string]any{"task_key": "WORK-1", "verdict": tc.verdict, "summary": "read it", "review_id": id.Hex()}
			if tc.verdict == taskmodel.ReviewBack {
				args["points"] = []map[string]any{{"likelihood": "now", "severity": "blocker", "what": "the empty name is accepted"}}
				h.updates(h.work, anyUpdate, nil)
			}
			named := false // the verdict has its commit stored
			c := h.keepsReview(h.work, func(*taskmodel.Review) bool { return true })
			if tc.replaced {
				h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), id.Hex(), c.ID).Return(errNotCurrent).Once()
			} else {
				h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), id.Hex(), c.ID).Return(nil).Once()
				h.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, c.ID, handSHA).RunAndReturn(func(context.Context, bson.ObjectID, string) error {
					named = true
					return nil
				}).Once()
				var err error
				if tc.fails {
					err = errors.New("no temporal")
				}
				merges.EXPECT().Task(mock.Anything, h.work.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
					assert.True(t, named, "judged before the verdict and its commit were stored")
					return err
				}).Once()
			}
			h.serve(func(s *mcpserver.Server) { s.WithMerges(merges) })
			text := h.must("review_task", args)
			if tc.fails {
				assert.Contains(t, text, "could not be judged again now", "the verdict stays, the reviewer is told")
			} else {
				assert.NotContains(t, text, "judged again")
			}
		})
	}
}

// The same for a review that iamhero asked of a Codex session.
func TestMCP_AskedCodexJudgesThePullRequestAgain(t *testing.T) {
	h := newHandRig(t)
	merges, asked := mocks.NewMerges(t), mocks.NewReactions(t)
	h.work.Status = taskmodel.StatusReview
	id, seen := bson.NewObjectID(), utc.Now()
	h.open = []eventmodel.SessionRow{h.openSession("codex-0199-ab", "codex")}
	record := reaction.Record{
		ID: bson.NewObjectID(), TaskID: h.work.ID, TaskKey: "WORK-1", Repo: "acme/app", SHA: handSHA, Review: tasktier.ReviewCodex,
		Holds: tasktier.HoldsNone, State: reaction.StateRequested, CreatedAt: seen,
		Attempts: []reaction.Attempt{{RunID: id, Model: reaction.CodexModel, Session: "codex-0199-ab", StartedAt: seen}},
	}
	h.caller.ID = "tok#codex-0199-ab"
	asked.EXPECT().Requests(mock.Anything, h.work.ID).Return([]reaction.Record{record}, nil)
	asked.EXPECT().ByTask(mock.Anything, h.work.ID).Return(nil, nil).Maybe()
	asked.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *reaction.Request) (*reaction.Request, error) { return q, nil }).Once()
	c := h.keepsReview(h.work, func(v *taskmodel.Review) bool { return v.Repo == "acme/app" })
	asked.EXPECT().Settle(mock.Anything, answerTo(&record), saysOf("ok", handSHA), h.work.Round()).Return(nil).Once()
	h.hands.EXPECT().AnswerReview(mock.Anything, h.work.ID.Hex(), id.Hex(), c.ID).Return(nil).Once()
	h.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, c.ID, handSHA).Return(nil).Once()
	merges.EXPECT().Task(mock.Anything, h.work.ID).Return(nil).Once()
	h.cfg.Reactions = asked
	h.serve(func(s *mcpserver.Server) { s.WithMerges(merges) })

	h.must("review_task", map[string]any{"task_key": "WORK-1", "session_id": "codex-0199-ab", "review_id": id.Hex(), "verdict": "ok", "summary": "read it"})
}
