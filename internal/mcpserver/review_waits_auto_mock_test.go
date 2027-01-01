package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// The workflow moves the task after an automatic back, so the answer says what will hold
// it, and the verdict itself says only what it asks for.
func TestMCP_AutomaticBackSaysWhatHolds(t *testing.T) {
	deploy := map[string]any{"kind": "deploy", "ref": strings.Repeat("d", 40)}
	window := map[string]any{"kind": "prod_window", "text": "a day of access log", "until": utc.Now().Add(time.Hour).Format(time.RFC3339)}
	for name, c := range map[string]struct {
		waits  map[string]any
		passed bool
		want   string
	}{
		"a commit nobody has seen": {deploy, false, "not on hold: iamhero does not know that commit"},
		"a hold that was lifted":   {deploy, true, "not on hold: that hold was lifted"},
		"a window":                 {window, false, "and then on hold: it waits for a day of access log"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.caller.ID = "tok#codex-1"
			r.work.Status = taskmodel.StatusReview
			if c.passed {
				r.work.HeldPassed = []string{"deploy:" + strings.Repeat("d", 40)}
			}
			reactions := mocks.NewReactions(t)
			r.cfg.Reactions = reactions
			reactions.EXPECT().ByTask(mock.Anything, r.work.ID).Return(nil, nil).Maybe()
			id := bson.NewObjectID()
			record := reaction.Record{
				ID: bson.NewObjectID(), TaskID: r.work.ID, SHA: strings.Repeat("a", 40), Holds: tasktier.HoldsBoth,
				Attempts: []reaction.Attempt{{RunID: id, Session: "codex-1", StartedAt: utc.Now()}},
			}
			reactions.EXPECT().Requests(mock.Anything, r.work.ID).Return([]reaction.Record{record}, nil)
			reactions.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *reaction.Request) (*reaction.Request, error) { return q, nil }).Once()
			reactions.EXPECT().Settle(mock.Anything, answerTo(&record), saysOf("back", record.SHA), r.work.Round()).Return(nil).Once()
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Maybe()
			stored := &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}
			r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(v *taskmodel.Review) bool {
				return v.WaitsFor != nil && !strings.Contains(strings.ToLower(v.Summary), "on hold")
			})).Return(stored, nil).Once()

			r.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, stored.ID, record.SHA).Return(nil).Once()
			got := r.serve().must("review_task", map[string]any{
				"task_key": "WORK-1", "review_id": id.Hex(), "verdict": "back", "summary": "not measured", "waits_for": c.waits,
				"points": []map[string]any{{"likelihood": "now", "severity": "blocker", "what": "no full day of log"}},
			})
			assert.Contains(t, got, "goes back to in_progress in a moment")
			assert.Contains(t, got, c.want)
		})
	}
}
