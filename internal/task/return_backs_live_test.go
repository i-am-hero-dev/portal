package task_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverysvc "iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// The record of the pull request stays at the backed commit; only what GitHub says counts.
func TestReturnBacks_GitHubDecides(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	back := &model.Comment{ID: bson.NewObjectID(), CreatedAt: at, Review: &model.Review{Verdict: model.ReviewBack, SHA: "aaaaaaa1"}}
	nothing := &model.Comment{CreatedAt: at.Add(time.Minute), Report: &model.Report{State: model.ReportReadyForReview, NoCode: true}}
	// An ok that a merge brought from another task answers no back of this one.
	imported := &model.Comment{CreatedAt: at.Add(time.Minute), MergedFrom: "DEMO-9", Review: &model.Review{Verdict: model.ReviewOK, SHA: "ccccccc3"}}
	open := func(sha string) deliverymodel.Live { return deliverymodel.Live{SHA: sha, State: deliverymodel.PROpen} }
	for name, c := range map[string]struct {
		said []*model.Comment
		live deliverymodel.Live
		err  error
		sent bool
	}{
		"pushed, the event is lost":   {live: open("bbbbbbb2")},
		"closed, nothing to commit":   {said: []*model.Comment{nothing}, live: deliverymodel.Live{SHA: "aaaaaaa1", State: deliverymodel.PRClosed}},
		"reset or open again":         {said: []*model.Comment{nothing}, live: open("aaaaaaa1"), sent: true},
		"GitHub does not answer":      {err: errors.New("503")},
		"merged after a lost push":    {live: deliverymodel.Live{SHA: "bbbbbbb2", State: deliverymodel.PRMerged}},
		"an imported ok, still there": {said: []*model.Comment{imported}, live: open("aaaaaaa1"), sent: true},
	} {
		t.Run(name, func(t *testing.T) {
			found := &model.Task{ID: bson.NewObjectID(), TenantID: "u1", Key: "DEMO-1", Status: model.StatusReview, StatusHistory: []model.StatusChange{
				{From: model.StatusInProgress, To: model.StatusReview, ActorType: "agent", ChangedAt: at.Add(2 * time.Minute)},
			}}
			tasks, comments := taskmocks.NewService(t), taskmocks.NewCommentService(t)
			records, github := deliverymocks.NewStorage(t), deliverymocks.NewPRHeads(t)
			tasks.EXPECT().GetByID(mock.Anything, found.ID.Hex()).Return(found, nil)
			comments.EXPECT().ListByTask(mock.Anything, found.ID.Hex()).Return(append([]*model.Comment{back}, c.said...), nil)
			records.EXPECT().Find(mock.Anything, found.ID).Return(&deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{
				{Repo: "acme/portal", Number: 7, State: deliverymodel.PROpen, HeadSHA: "aaaaaaa1", Branch: "hero/DEMO-1"},
			}}, nil)
			github.EXPECT().Head(mock.Anything, "u1", "acme/portal", 7).Return(c.live, c.err)
			moves := 0
			tasks.EXPECT().Update(mock.Anything, found.ID.Hex(), mock.Anything).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*model.Task, error) {
				moves++
				return found, nil
			}).Maybe()
			r := &task.ReturnBacks{
				Returned: noTasks,
				InReview: func(context.Context) ([]*model.Task, error) { return []*model.Task{found}, nil },
				Tasks:    tasks,
				Gate: task.BackGate{Comments: comments, Heads: deliverysvc.LiveHeads{Storage: records, GitHub: github},
					History: func(context.Context, string) ([]*model.DescriptionChange, error) { return nil, nil }},
			}

			for range 2 {
				require.Equal(t, c.err != nil, r.Run(t.Context()) != nil)
			}

			// The mock keeps the task in review, so each sweep that sends it back moves it again.
			if c.sent {
				assert.Positive(t, moves)
			} else {
				assert.Zero(t, moves)
			}
		})
	}
}
