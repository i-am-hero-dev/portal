package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	eventmodel "iamhero.dev/internal/event/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// askedLook fails as often as fails says.
type askedLook struct {
	reqs   []delivery.AutoMergeRequest
	passes []string
	fails  int
}

func (a *askedLook) Look(_ context.Context, r delivery.AutoMergeRequest, pass string) error {
	a.reqs, a.passes = append(a.reqs, r), append(a.passes, pass)
	if len(a.reqs) <= a.fails {
		return errors.New("temporal: down")
	}
	return nil
}

func TestOnScenarios_WakesTheOpenPullRequests(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	rec := &model.Delivery{TaskID: task.ID, TaskKey: task.Key, PRs: []model.PR{
		{Repo: "Acme/App", Number: 7, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha1},
		{Repo: "acme/app", Number: 6, State: "closed", Branch: "hero/DEMO-1", HeadSHA: sha2},
	}}
	store := deliverymocks.NewStorage(t)
	for id, reply := range map[string]struct {
		rec *model.Delivery
		err error
	}{"t1": {rec, nil}, "t2": {nil, delivery.ErrNotFound}} {
		store.EXPECT().Find(ofTenant(id), task.ID).Return(reply.rec, reply.err)
	}
	event := func(tenantID string, data any, panels ...string) *eventmodel.Event {
		e, err := eventmodel.NewEvent("task.updated", "t1", "task-service", data)
		require.NoError(t, err)
		e.TenantID, e.Meta.TaskPanels = tenantID, panels
		return e
	}
	for name, c := range map[string]struct {
		evt  *eventmodel.Event
		want int
	}{
		"an answer or a verdict":  {event("t1", task, "scenarios", "report"), 1},
		"another change":          {event("t1", task, "head"), 0},
		"no word on what changed": {event("t1", task), 0},
		"another tenant":          {event("t2", task, "scenarios"), 0},
		"no tenant":               {event("", task, "scenarios"), 0},
		"about no task":           {event("t1", map[string]string{"id": "x"}, "scenarios"), 0},
		"names the task":          {event("t1", map[string]string{"taskID": task.ID.Hex()}, "scenarios"), 1},
	} {
		start := &askedLook{}
		require.NoError(t, (&ScenarioEvents{Records: store, Start: start}).On(context.Background(), c.evt), name)
		require.Len(t, start.reqs, c.want, name)
		if c.want > 0 {
			assert.Equal(t, sha1, start.reqs[0].SHA)
			assert.Equal(t, "t1", start.reqs[0].TenantID)
			assert.Equal(t, []string{c.evt.EventID}, start.passes)
		}
	}
	// A failed event is not delivered again, so it is tried again here.
	for fails, asked := range map[int]int{1: 2, 9: 3} {
		start := &askedLook{fails: fails}
		err := (&ScenarioEvents{Records: store, Start: start, Pauses: make([]time.Duration, 3)}).On(context.Background(), event("t1", task, "scenarios"))
		assert.Equal(t, fails == 9, err != nil)
		assert.Len(t, start.reqs, asked)
	}
}
