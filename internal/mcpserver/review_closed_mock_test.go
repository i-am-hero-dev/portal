package mcpserver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An ok on the commit of the back that had sent the task to work puts it back in review,
// unless the author pushed since: the ok does not speak for that work.
func TestReviewTask_AnOkThatReplacesTheBackRestoresTheReview(t *testing.T) {
	for name, pushed := range map[string]bool{"nothing was pushed": false, "a newer push": true} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			start := utc.Now().Add(-rvHour)
			at := func(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }
			back := &taskmodel.Comment{AuthorID: "tok-work#7-200-6", CreatedAt: at(1), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: rvSHA}}
			ok := &taskmodel.Comment{AuthorID: "tok-work#7-200-6", CreatedAt: at(3), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rvSHA}}
			v.said = []*taskmodel.Comment{back, ok}
			v.caller.ID = "tok-work#7-200-6"
			v.work.Status = taskmodel.StatusInProgress
			v.work.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "tok-work#7-200-6", ChangedAt: at(2), SentBackAt: rvSHA}}
			head := rvSHA
			if pushed {
				head = strings.Repeat("d", 40)
			}
			d := v.delivery(rvHead(v, rvSHA), delivery.Belongs{Own: true})
			d.EXPECT().OpenHeads(mock.Anything, []bson.ObjectID{v.work.ID}).
				Return(map[bson.ObjectID]taskmodel.PullHeads{v.work.ID: {Last: []string{head}}}, nil)
			id := v.held(rvSHA)
			v.stores()
			v.answered(id, rvSHA)
			const said = "this ok replaces the back on the same commit"
			if pushed { // no update is expected
				text := v.serve().must("review_task", v.verdict(id, "ok"))
				assert.NotContains(t, text, said)
				assert.Contains(t, text, `"status":"in_progress"`)
				return
			}
			v.updates(v.work, func(in *task.UpdateInput) bool { return in.RestoresReview && *in.Status == taskmodel.StatusReview }, nil)
			assert.Contains(t, v.serve().must("review_task", v.verdict(id, "ok")), said)
		})
	}
}
