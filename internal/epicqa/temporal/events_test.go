package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var errAway = errors.New("Temporal is away")

// board has the tasks of a tenant, takes the signals and publishes nothing.
type board struct {
	event.Publisher
	tasks map[bson.ObjectID]*taskmodel.Task
	asked []Input
	ids   []string
	fail  error
	out   *outbox
	slow  time.Duration // how long each read of a task takes
}

func (b *board) Publish(context.Context, *eventmodel.Event) error { return nil }

func (b *board) add(parent *taskmodel.Task, status string) *taskmodel.Task {
	t := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "acme", Status: status}
	if parent != nil {
		t.ParentTaskID = &parent.ID
	}
	b.tasks[t.ID] = t
	return t
}

func (b *board) FindByID(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	if t := b.tasks[id]; t != nil {
		return t, nil
	}
	return nil, errx.NotFound("task not found")
}

func (b *board) CountSubtasks(ctx context.Context, parents []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	time.Sleep(b.slow)
	out := map[string]taskmodel.SubtaskCount{}
	for _, t := range b.tasks {
		for _, p := range parents {
			if t.ParentTaskID != nil && *t.ParentTaskID == p && t.TenantID == tenant.Get(ctx) {
				c := out[p.Hex()]
				c.Add(t.Status, 1)
				out[p.Hex()] = c
			}
		}
	}
	return out, nil
}

func (b *board) SignalWithStartWorkflow(_ context.Context, id, _ string, arg any, _ client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) {
	if b.fail != nil {
		return nil, b.fail
	}
	b.asked, b.ids = append(b.asked, arg.(Input)), append(b.ids, id)
	return nil, nil
}

func (b *board) events() *Events {
	if b.out == nil {
		b.out = &outbox{}
	}
	return &Events{Tasks: b, Start: &Starter{TC: b, Queue: "q"}, Pending: b.out, Log: zap.NewNop()}
}

// publish publishes the event in a request of alice, lets the consumer of the stream mark
// it, and drains the outbox, as the sweep does a minute later.
func (b *board) publish(t *testing.T, eventType string, data any) {
	t.Helper()
	e, err := eventmodel.NewEvent(eventType, "acme", "test", data)
	require.NoError(t, err)
	ev := b.events()
	require.NoError(t, ev.Publisher(b).Publish(actor.WithOwner(t.Context(), "alice"), e))
	assert.Empty(t, b.out.rows, "the request itself marks nothing")
	assert.Equal(t, "alice", e.Meta.Actor, "only who made the change goes with the event")
	require.NoError(t, ev.Handle(t.Context(), e))
	assert.Empty(t, b.asked, "the consumer asks Temporal nothing either")
	err = (&Sweep{Events: ev}).drain(t.Context())
	if b.fail == nil {
		require.NoError(t, err)
		assert.Empty(t, b.out.rows, "every row is cleared, also that of a task that is no epic")
	}
}

func TestEvents_AskForAFinishedEpic(t *testing.T) {
	about := func(id bson.ObjectID, kind string) map[string]string {
		return map[string]string{"taskID": id.Hex(), "type": kind}
	}
	for name, c := range map[string]struct {
		publish func(b *board, epic, sub *taskmodel.Task)
		asked   bool
	}{
		"its last subtask closed": {func(b *board, _, sub *taskmodel.Task) { b.publish(t, "task.updated", sub) }, true},
		"a subtask was deleted":   {func(b *board, _, sub *taskmodel.Task) { b.publish(t, "task.deleted", sub) }, true},
		"it changed itself":       {func(b *board, epic, _ *taskmodel.Task) { b.publish(t, "task.updated", epic) }, true},
		"a decision": {func(b *board, epic, _ *taskmodel.Task) {
			b.publish(t, "task.comment.created", about(epic.ID, "decision"))
		}, true},
		"a deleted decision": {func(b *board, epic, _ *taskmodel.Task) {
			b.publish(t, "task.comment.deleted", about(epic.ID, "decision"))
		}, true},
		"another comment":       {func(b *board, epic, _ *taskmodel.Task) { b.publish(t, "task.comment.created", about(epic.ID, "note")) }, false},
		"a commit of a subtask": {func(b *board, _, sub *taskmodel.Task) { b.publish(t, live.DeliveryChangedTopic, about(sub.ID, "")) }, true},
		"a commit of a deleted task": {func(b *board, _, _ *taskmodel.Task) {
			b.publish(t, live.DeliveryChangedTopic, about(bson.NewObjectID(), ""))
		}, false},
		"a claim": {func(b *board, _, sub *taskmodel.Task) { b.publish(t, "task.claimed", sub) }, false},
		"a subtask is still open": {func(b *board, epic, sub *taskmodel.Task) {
			b.add(epic, taskmodel.StatusReview)
			b.publish(t, "task.updated", sub)
		}, false},
		"a cancelled subtask does not count": {func(b *board, epic, _ *taskmodel.Task) {
			b.publish(t, "task.updated", b.add(epic, taskmodel.StatusCancelled))
		}, true},
	} {
		b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}}
		epic := b.add(nil, taskmodel.StatusReview)
		sub := b.add(epic, taskmodel.StatusDone)
		c.publish(b, epic, sub)
		if !c.asked {
			assert.Empty(t, b.asked, name)
			continue
		}
		assert.Equal(t, []Input{{TenantID: "acme", EpicID: epic.ID.Hex(), Person: "alice"}}, b.asked, name)
		assert.Equal(t, []string{"epic-qa-" + epic.ID.Hex()}, b.ids, name)
	}
}

// The task is stored: what fails here changes nothing for whoever closed it, and the
// mark waits in the outbox until Temporal is back.
func TestSweep_PendingWaitsForTemporal(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}, fail: errAway}
	epic := b.add(nil, taskmodel.StatusReview)
	b.publish(t, "task.updated", b.add(epic, taskmodel.StatusDone))
	assert.Empty(t, b.asked)
	require.NotEmpty(t, b.out.rows, "kept for the next pass")

	b.fail = nil
	require.NoError(t, (&Sweep{Events: b.events()}).drain(t.Context()))
	assert.Equal(t, []Input{{TenantID: "acme", EpicID: epic.ID.Hex(), Person: "alice"}}, b.asked)
	assert.Empty(t, b.out.rows, "cleared once Temporal took it")
}

// A delivery or a decision alone leaves the updatedAt of every task old: the mark, not
// the scan of changed tasks, finds the epic.
func TestSweep_PendingWithOldTimestamps(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	epic := b.add(nil, taskmodel.StatusReview)
	sub := b.add(epic, taskmodel.StatusDone)
	ev := b.events()
	require.NoError(t, ev.Pending.Mark(tenant.Set(t.Context(), "acme"), "acme", []bson.ObjectID{sub.ID, epic.ID}, "alice", utc.Now().Add(-7*24*time.Hour)))
	s := &Sweep{Events: ev, Touched: func(context.Context, time.Time) ([]*taskmodel.Task, error) { return nil, nil }}
	require.NoError(t, s.Run(t.Context()))
	assert.Equal(t, []Input{{TenantID: "acme", EpicID: epic.ID.Hex(), Person: "alice"}}, b.asked)
}

func TestSweep_AsksForFinishedEpics(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	done, open := b.add(nil, taskmodel.StatusReview), b.add(nil, taskmodel.StatusReview)
	touched := []*taskmodel.Task{b.add(done, taskmodel.StatusDone), b.add(done, taskmodel.StatusDone), b.add(open, taskmodel.StatusDone), done}
	b.add(open, taskmodel.StatusTodo)
	other := b.add(nil, taskmodel.StatusReview)
	sub := b.add(other, taskmodel.StatusDone)
	other.TenantID, sub.TenantID = "globex", "globex"
	s := &Sweep{Events: b.events(), Touched: func(context.Context, time.Time) ([]*taskmodel.Task, error) { return append(touched, sub), nil }}
	require.NoError(t, s.Scan(t.Context()))
	assert.ElementsMatch(t, []Input{{TenantID: "acme", EpicID: done.ID.Hex()}, {TenantID: "globex", EpicID: other.ID.Hex()}}, b.asked)

	b.fail = errAway
	require.ErrorIs(t, s.Scan(t.Context()), errAway)
	require.NoError(t, (&Sweep{}).Run(t.Context()), "switched off")
}

// A row that fails goes behind the others, and the good rows of the same pass are cleared.
func TestSweep_OneFailingRowAmongGoodOnes(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	epic := b.add(nil, taskmodel.StatusReview)
	sub := b.add(epic, taskmodel.StatusDone)
	ev := b.events()
	gone := bson.NewObjectID() // a task deleted since: CountSubtasks has no entry
	old := utc.Now().Add(-time.Hour)
	require.NoError(t, ev.Pending.Mark(t.Context(), "acme", []bson.ObjectID{gone, sub.ID, epic.ID}, "alice", old))
	b.fail = errAway
	require.ErrorIs(t, (&Sweep{Events: ev}).drain(t.Context()), errAway)
	require.Len(t, b.out.rows, 1, "only the epic that Temporal did not take stays")
	assert.Equal(t, epic.ID, b.out.rows[0].TaskID)
	assert.True(t, b.out.rows[0].ChangedAt.After(old), "behind the others now")
}

// A backlog bigger than one batch is drained in one pass; a batch with a failure ends it,
// so the rows that failed are not read again at once.
func TestSweep_DrainsMoreThanOneBatch(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	ev := b.events()
	ids := make([]bson.ObjectID, drainBatch+1)
	for i := range ids {
		ids[i] = bson.NewObjectID() // tasks without subtasks: cleared without a signal
	}
	require.NoError(t, ev.Pending.Mark(t.Context(), "acme", ids, "", utc.Now()))
	require.NoError(t, (&Sweep{Events: ev}).drain(t.Context()))
	assert.Empty(t, b.out.rows)
}

// A batch with a failure ends the pass: the rows that failed are behind the others now,
// and a next batch would read them again at once.
func TestSweep_AFailedBatchEndsThePass(t *testing.T) {
	b := &board{tasks: map[bson.ObjectID]*taskmodel.Task{}, fail: errAway}
	ev := b.events()
	epic := b.add(nil, taskmodel.StatusReview)
	b.add(epic, taskmodel.StatusDone)
	ids := []bson.ObjectID{epic.ID}
	for range drainBatch - 1 {
		ids = append(ids, bson.NewObjectID())
	}
	require.NoError(t, ev.Pending.Mark(t.Context(), "acme", ids, "", utc.Now().Add(-time.Minute)))
	require.ErrorIs(t, (&Sweep{Events: ev}).drain(t.Context()), errAway)
	require.Len(t, b.out.rows, 1, "the full batch was read once, its failed row kept")
}
