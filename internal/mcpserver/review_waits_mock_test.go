package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// backThatWaits is a back of review_task that says what it waits for.
func backThatWaits(waits map[string]any) map[string]any {
	return map[string]any{
		"task_key": "WORK-1", "verdict": "back", "summary": "not measured yet", "waits_for": waits,
		"points": []map[string]any{{"likelihood": "now", "severity": "blocker", "what": "no full day of log"}},
	}
}

// A time that is over is refused before anything is stored.
func TestMCP_ReviewBackWaitsForNothingPast(t *testing.T) {
	r := newRig(t)
	got := r.serve().refused("review_task", backThatWaits(map[string]any{"kind": "prod_window", "text": "a day", "until": "2020-01-01"}))
	assert.Contains(t, got, "in the future")
}

// The verdict keeps what the back waits for, and the answer says why a commit does not
// put the task on hold.
func TestMCP_ReviewBackThatWaits(t *testing.T) {
	sha := strings.Repeat("c", 40)
	deploy := map[string]any{"kind": "deploy", "ref": strings.ToUpper(sha)}
	window := map[string]any{"kind": "prod_window", "text": "a  day of\naccess log", "until": utc.Now().Add(time.Hour).Format(time.RFC3339)}
	for name, c := range map[string]struct {
		waits  map[string]any
		live   []deliverymodel.Commit
		deploy []deliverymodel.Deploy
		passed bool
		holds  bool
		want   string
	}{
		"a window":                  {waits: window, holds: true, want: `"status":"hold"`},
		"a commit not live yet":     {waits: deploy, live: []deliverymodel.Commit{{SHA: sha}}, holds: true, want: "on hold until what it waits for is there"},
		"a commit that is live":     {waits: deploy, live: []deliverymodel.Commit{{SHA: sha, OnDefault: true, At: utc.Now().Add(-time.Hour)}}, deploy: []deliverymodel.Deploy{{Env: deliverymodel.EnvProduction, SHA: sha, At: utc.Now()}}, want: "not on hold: that commit is live already"},
		"a commit nobody has seen":  {waits: deploy, want: "not on hold: iamhero does not know that commit"},
		"a hold that somebody lift": {waits: deploy, passed: true, want: "not on hold: that hold was lifted"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.work.Status = taskmodel.StatusReview
			if c.passed {
				r.work.HeldPassed = []string{"deploy:" + sha}
			}
			deliveries := mocks.NewDeliveries(t)
			r.cfg.Deliveries = deliveries
			deliveries.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{Commits: c.live, Deploys: c.deploy}, nil).Maybe()
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Maybe()
			kept := mock.MatchedBy(func(v *taskmodel.Review) bool {
				w := v.WaitsFor
				return w != nil && (w.Ref == sha || w.Text == "a day of access log" && w.Until != nil)
			})
			r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), kept).
				Return(&taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}, nil).Once()
			r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
				return *in.Status == taskmodel.StatusInProgress
			})).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*taskmodel.Task, error) {
				after := *r.work
				after.Status = taskmodel.StatusInProgress
				if c.holds {
					after.Status = taskmodel.StatusHold
				}
				return &after, nil
			}).Once()

			assert.Contains(t, r.serve().must("review_task", backThatWaits(c.waits)), c.want)
		})
	}
}
