package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// endDesk is the task of a review that ended: what is said on it and which review is ended.
type endDesk struct {
	task  *taskmodel.Task
	said  []string
	ended []string
	ids   map[bson.ObjectID]bool // of the comments
	first func()                 // runs once, before the first comment is stored

	events []model.SessionEvent // of the run

	trail   *svcmocks.EndTrail
	tasks   *taskmocks.Storage
	reviews *svcmocks.ReviewEnder
}

func newEndDesk(t *testing.T, of *taskmodel.Task) *endDesk {
	t.Helper()
	d := &endDesk{task: of, tasks: taskmocks.NewStorage(t), reviews: svcmocks.NewReviewEnder(t)}
	d.trail = svcmocks.NewEndTrail(t)
	d.trail.EXPECT().EndTrail(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *model.Run) ([]model.SessionEvent, error) {
		return d.events, nil
	}).Maybe()
	d.tasks.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		if d.task == nil {
			return nil, task.ErrTaskNotFound
		}
		return d.task, nil
	}).Maybe()
	d.reviews.EXPECT().EndReview(mock.Anything, of.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _, id string) error {
		d.ended = append(d.ended, id)
		return nil
	}).Maybe()
	return d
}

func (d *endDesk) comment(_ context.Context, id, _ bson.ObjectID, text string) error {
	if f := d.first; f != nil {
		d.first = nil
		f()
	}
	if d.ids[id] {
		return nil
	}
	if d.ids == nil {
		d.ids = map[bson.ObjectID]bool{}
	}
	d.ids[id] = true
	d.said = append(d.said, text)
	return nil
}

// asked is the journal row of a request that nobody answered.
func asked(seq int64, id, tool, input string) model.SessionEvent {
	raw, _ := json.Marshal(agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: id, Tool: tool, Input: []byte(`"` + input + `"`)}}) //nolint:errchkjson // a test value
	return model.SessionEvent{Seq: seq, Kind: string(agent.EventApproval), Request: id, Payload: string(raw)}
}
