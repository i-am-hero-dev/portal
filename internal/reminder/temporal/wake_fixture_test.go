package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	pushservice "iamhero.dev/internal/push/service"
	remindermocks "iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/temporal/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

var noPush pushservice.Result

// wakeWorld is everybody a wake-up talks to, with what they were asked to do.
type wakeWorld struct {
	r     *model.Reminder
	task  *taskmodel.Task
	store *remindermocks.Storage
	push  *mocks.OwnerPush
	send  *mocks.OnceSender
	acts  *Activities
	now   time.Time

	pushed, persons []string
	messages        map[bson.ObjectID]string // the session of each message id that was sent
	status          string
	disabled        int
}

// wakeRig is a check task of the tenant acme that two live sessions worked on, one of a member.
func wakeRig(t *testing.T) *wakeWorld {
	t.Helper()
	now := utc.Now()
	checked := bson.NewObjectID()
	tk := &taskmodel.Task{
		ID: bson.NewObjectID(), Key: "DEMO-7", Title: "Read the logs", Status: taskmodel.StatusTodo, DeferUntil: &now,
		Links: []taskmodel.Link{{Kind: taskmodel.LinkChecks, URL: "DEMO-1", Key: taskmodel.ChecksKey(checked)}},
	}
	r := &model.Reminder{ID: model.WakeID(tk.ID, now), TenantID: "acme", TaskID: tk.ID, Channel: model.ChannelWake, Enabled: true, At: &now}
	w := &wakeWorld{
		r: r, task: tk, now: now, messages: map[bson.ObjectID]string{},
		store: remindermocks.NewStorage(t), push: mocks.NewOwnerPush(t), send: mocks.NewOnceSender(t),
	}
	w.store.EXPECT().FindByID(inTenant("acme"), r.ID).Return(r, nil)
	tasks := taskmocks.NewStorage(t)
	tasks.EXPECT().FindByID(inTenant("acme"), tk.ID).Return(tk, nil)
	tasks.EXPECT().FindByID(inTenant("acme"), checked).Return(&taskmodel.Task{ID: checked}, nil).Maybe()
	workers := []eventmodel.Session{liveSession("s1", "", "", now), liveSession("s2", "", "", now)}
	workers[1].OwnerID = "bob"
	people, held := mocks.NewTenantPeople(t), mocks.NewTaskWorkers(t)
	people.EXPECT().OwnerOf(inTenant("acme"), "acme").Return("alice", nil)
	people.EXPECT().IsMember(inTenant("acme"), "acme", "bob").Return(true, nil)
	held.EXPECT().WorkedOn(inTenant("acme"), tk.CheckedIDs()).Return(workers, nil)
	held.EXPECT().ListRoutes(inTenant("acme")).Return(nil, nil)
	w.acts = NewActivities(w.store, tasks, nil, zap.NewNop()).WithClock(func() time.Time { return now }).
		WithWakes(WakeDelivery{People: people, Push: w.push, Workers: held, Send: w.send})
	return w
}

func (w *wakeWorld) claims(got ...bool) {
	for _, mine := range got {
		w.store.EXPECT().ClaimOwner(inTenant("acme"), w.r.ID).Return(mine, nil).Once()
	}
}

// pushes expects one push that reaches the owner.
func (w *wakeWorld) pushes() {
	w.push.EXPECT().DeliverToUser(inTenant("acme"), "alice", wakePayload(w.task)).
		Run(func(_ context.Context, user string, _ pushservice.Payload) { w.pushed = append(w.pushed, user) }).
		Return(pushservice.Result{Sent: 2}, nil).Once()
}

// sends expects one message to the session, which answers err.
func (w *wakeWorld) sends(sessionID string, err error) {
	w.send.EXPECT().SendToSessionOnce(inTenant("acme"), w.r.MessageID(sessionID), sessionID, mock.Anything, SchedulerSender).
		Run(func(ctx context.Context, id bson.ObjectID, session, _, _ string) {
			if err == nil {
				w.messages[id] = session
				w.persons = append(w.persons, actor.Owner(ctx))
			}
		}).Return(&agentmsg.Message{}, err).Once()
}

// finishes expects the run to be recorded and the one-time reminder switched off.
func (w *wakeWorld) finishes() {
	w.store.EXPECT().RecordRun(inTenant("acme"), w.r.ID, w.now, mock.Anything, false).
		Run(func(_ context.Context, _ bson.ObjectID, _ time.Time, status string, _ bool) { w.status = status }).Return(nil).Once()
	w.store.EXPECT().Disable(inTenant("acme"), w.r.ID).Run(func(context.Context, bson.ObjectID) { w.disabled++ }).Return(nil).Once()
}

// stored makes the reminder read as the storage holds it after the finished run.
func (w *wakeWorld) stored() { w.r.LastRunAt, w.r.LastStatus, w.r.Enabled = &w.now, w.status, false }

func (w *wakeWorld) deliver() error {
	return w.acts.Deliver(context.Background(), FireInput{ReminderID: w.r.ID.Hex(), TenantID: "acme"})
}
