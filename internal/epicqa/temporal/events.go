package temporal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Outbox keeps the tasks whose epic has to be asked about (storage.Pending).
type Outbox interface {
	Mark(ctx context.Context, tenantID string, ids []bson.ObjectID, person string, at time.Time) error
	List(ctx context.Context, limit int) ([]model.Pending, error)
	Done(ctx context.Context, r model.Pending) error
	Later(ctx context.Context, r model.Pending, at time.Time) error
}

// Tasks is what tells whether a task is a finished epic.
type Tasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	// CountSubtasks has no entry for a task without subtasks.
	CountSubtasks(ctx context.Context, parentIDs []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error)
}

// Events asks for a look at the epics that an event may have made ready for a round.
type Events struct {
	Tasks Tasks
	Start *Starter
	// Pending is where an event marks its tasks; the sweep asks for them. The request
	// itself never waits for Temporal.
	Pending Outbox
	Log     *zap.Logger
}

// Publisher looks at each event after next published it: what it tells of is stored by then.
func (e *Events) Publisher(next event.Publisher) event.Publisher { return &publisher{next, e} }

type publisher struct {
	event.Publisher
	events *Events
}

// Publish implements event.Publisher. It only stamps who made the change on the event:
// marking its epic is left to Handle, which reads the stream outside the request, so a
// write of a page waits for nothing more than before.
func (p *publisher) Publish(ctx context.Context, e *eventmodel.Event) error {
	if e.Meta.Actor == "" {
		e.Meta.Actor = actor.Owner(ctx)
	}
	return p.Publisher.Publish(ctx, e)
}

// Topics are the events that Handle reads.
var Topics = []string{"task.updated", "task.deleted", "task.comment.created", "task.comment.deleted", live.DeliveryChangedTopic}

// markTries is how often Handle tries a mark: the stream acks a failed event, so a brief
// error of MongoDB would otherwise lose it.
const markTries = 3

// Handle marks the tasks of an event in the outbox, for a consumer group of the event
// stream. A mark that failed every try is logged by the router; the scan makes up for it
// only when a task of the epic changed (see the DoD).
func (e *Events) Handle(ctx context.Context, evt *eventmodel.Event) error {
	ctx = tenant.Set(ctx, evt.TenantID)
	var err error
	for try := range markTries {
		if err = e.took(ctx, evt); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(try+1) * 200 * time.Millisecond):
		}
	}
	return err
}

// about is what the events of tasks, comments and deliveries say about their task.
type about struct {
	ID           bson.ObjectID  `json:"id"`     // of a task
	TaskID       bson.ObjectID  `json:"taskID"` // of a comment or a delivery
	ParentTaskID *bson.ObjectID `json:"parentTaskID"`
	Type         string         `json:"type"`
}

func (e *Events) took(ctx context.Context, evt *eventmodel.Event) error {
	switch evt.EventType {
	case "task.updated", "task.deleted", "task.comment.created", "task.comment.deleted", live.DeliveryChangedTopic:
	default:
		return nil
	}
	var a about
	if err := json.Unmarshal(evt.Data, &a); err != nil {
		return fmt.Errorf("read the event: %w", err)
	}
	var ids []bson.ObjectID
	switch evt.EventType {
	case "task.comment.created", "task.comment.deleted":
		if a.Type != taskmodel.CommentDecision {
			return nil // no other comment is part of the contract
		}
		ids = append(ids, a.TaskID)
	case live.DeliveryChangedTopic:
		t, err := e.Tasks.FindByID(ctx, a.TaskID)
		if errx.HTTPStatus(err) == http.StatusNotFound {
			return nil // the task was deleted since: its epic got an event of its own
		}
		if err != nil {
			return fmt.Errorf("load the task of a delivery: %w", err)
		}
		ids = withParent(t.ID, t.ParentTaskID)
	default:
		ids = withParent(a.ID, a.ParentTaskID)
	}
	return e.Pending.Mark(ctx, evt.TenantID, ids, evt.Meta.Actor, utc.Now())
}

func withParent(id bson.ObjectID, parent *bson.ObjectID) []bson.ObjectID {
	if parent == nil {
		return []bson.ObjectID{id}
	}
	return []bson.ObjectID{id, *parent}
}

// Ask asks for a look at those of the tasks whose subtasks are all done. ctx carries the
// tenant.
func (e *Events) Ask(ctx context.Context, tenantID string, ids []bson.ObjectID, person string) error {
	counts, err := e.Tasks.CountSubtasks(ctx, ids)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if c := counts[id.Hex()]; c.Total > 0 && c.Done == c.Total {
			errs = append(errs, e.Start.Ask(ctx, tenantID, id, person))
		}
	}
	return errors.Join(errs...)
}
