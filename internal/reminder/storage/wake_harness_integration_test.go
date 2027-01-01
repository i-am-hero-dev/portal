//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/audit"
	eventbus "iamhero.dev/internal/event/model"
	projectstore "iamhero.dev/internal/project/storage"
	pushservice "iamhero.dev/internal/push/service"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	remindersvc "iamhero.dev/internal/reminder/service"
	reminderstore "iamhero.dev/internal/reminder/storage"
	remindertemporal "iamhero.dev/internal/reminder/temporal"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type nopPublisher struct{}

func (nopPublisher) Publish(context.Context, *eventbus.Event) error { return nil }
func (nopPublisher) Close() error                                   { return nil }

type people struct{}

func (people) OwnerOf(context.Context, string) (string, error) { return "alice", nil }

func (people) IsMember(_ context.Context, _, user string) (bool, error) { return user != "gone", nil }

type phone struct{ got []pushservice.Payload }

func (p *phone) DeliverToUser(_ context.Context, user string, pl pushservice.Payload) (pushservice.Result, error) {
	if user == "alice" {
		p.got = append(p.got, pl)
	}
	return pushservice.Result{Sent: 1}, nil
}

// world is the real task service, wake-ups, delivery, agent inbox and storages; Temporal's timers,
// the push service and the clock are stand-ins. The clock runs an hour behind the real one: a part
// that reads the real time fails every run, not only when the machine slept in the middle of a test.
type world struct {
	t       *testing.T
	tenant  string // of this test alone, in the database of the package
	ctx     context.Context
	ses     *mg.Session
	tasks   *tasksvc.TaskService
	wakes   *remindersvc.Wakes
	acts    *remindertemporal.Activities
	timers  *timers
	phone   *phone
	project bson.ObjectID
	now     time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	bg, log := context.Background(), zap.NewNop()
	ses := dockermongo.PackageDatabase(t)
	tid := "acme-" + bson.NewObjectID().Hex()

	w := &world{
		t: t, ses: ses, tenant: tid, timers: &timers{pending: map[string]*model.Reminder{}}, phone: &phone{}, project: bson.NewObjectID(),
		now: utc.Now().Add(-time.Hour).Truncate(time.Millisecond), ctx: actor.Set(tenant.Set(bg, tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"}),
	}
	clock := func() time.Time { return w.now }
	store := taskstore.NewMongoStorage(ses, log)
	require.NoError(t, store.EnsureIndexes(bg))
	reminders := reminderstore.NewMongoStorage(ses)
	require.NoError(t, reminders.EnsureIndexes(bg))
	events := eventstore.NewMongoStorage(ses)
	inbox, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: store, Logger: log, Sessions: events, Intervals: events, Clock: clock})
	require.NoError(t, err)
	w.tasks, err = tasksvc.New(tasksvc.Config{
		Storage: store, ProjectStorage: projectstore.NewMongoStorage(ses, log), Publisher: nopPublisher{},
		AuditService: audit.NewNoOpService(), Logger: log,
	})
	require.NoError(t, err)
	w.wakes = &remindersvc.Wakes{Reminders: reminders, Tasks: store, Scheduler: w.timers, Log: log, Clock: clock}
	w.tasks.SetWake(w.wakes.TaskChanged)
	w.acts = remindertemporal.NewActivities(reminders, store, nil, log).WithClock(clock).
		WithWakes(remindertemporal.WakeDelivery{People: people{}, Push: w.phone, Workers: events, Send: inbox})
	w.addProject(w.project, "DEMO")
	// Reconcile spans tenants: a date left behind would be planned by the next test.
	t.Cleanup(func() {
		_, err := ses.Collection("tasks").DeleteMany(bg, bson.D{{Key: "tenantID", Value: tid}})
		require.NoError(t, err)
	})
	return w
}

func (w *world) addProject(id bson.ObjectID, key string) {
	w.t.Helper()
	_, err := w.ses.Collection("projects").InsertOne(w.ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: w.tenant}, {Key: "key", Value: key}, {Key: "name", Value: key}})
	require.NoError(w.t, err)
}

func (w *world) create(in *task.CreateInput) *taskmodel.Task {
	w.t.Helper()
	if in.ProjectID == "" {
		in.ProjectID = w.project.Hex()
	}
	got, err := w.tasks.Create(w.ctx, in)
	require.NoError(w.t, err)
	return got
}

// check is a task that verifies build and waits for that long.
func (w *world) check(build *taskmodel.Task, wait time.Duration) *taskmodel.Task {
	w.t.Helper()
	return w.create(&task.CreateInput{Title: "Read a day of logs", DeferUntil: w.in(wait), Links: []taskmodel.Link{{Kind: taskmodel.LinkChecks, URL: build.Key}}})
}

func (w *world) in(d time.Duration) string { return w.now.Add(d).Format(time.RFC3339Nano) }

func (w *world) update(t *taskmodel.Task, in *task.UpdateInput) {
	w.t.Helper()
	_, err := w.tasks.Update(w.ctx, t.ID.Hex(), in)
	require.NoError(w.t, err)
}

// worked stores a session of owner that held t and has let it go since.
func (w *world) worked(t *taskmodel.Task, id, owner string, live bool) {
	w.t.Helper()
	seen, ended := w.now, w.now
	_, err := w.ses.Collection("agent_sessions").InsertOne(w.ctx, &eventmodel.Session{
		ID: bson.NewObjectID(), TenantID: w.tenant, OwnerID: owner, SessionID: id, ChannelSeenAt: &seen, LastEventAt: seen, Closed: !live,
	})
	require.NoError(w.t, err)
	_, err = w.ses.Collection("agent_session_tasks").InsertOne(w.ctx, &eventmodel.Interval{
		ID: bson.NewObjectID(), TenantID: w.tenant, SessionID: id, TaskID: t.ID, TaskKey: t.Key, From: ended.Add(-time.Hour), To: &ended,
	})
	require.NoError(w.t, err)
}

// pass moves the clock and lets every timer that is due fire.
func (w *world) pass(d time.Duration) {
	w.t.Helper()
	w.now = w.now.Add(d)
	for id, r := range w.timers.pending {
		if !r.At.After(w.now) {
			delete(w.timers.pending, id)
			w.fire(id)
		}
	}
}

func (w *world) fire(id string) {
	w.t.Helper()
	require.NoError(w.t, w.acts.Deliver(context.Background(), remindertemporal.FireInput{ReminderID: id, TenantID: w.tenant}))
}

// inbox returns the texts queued for a session.
func (w *world) inbox(session string) []string {
	w.t.Helper()
	cur, err := w.ses.Collection("agent_messages").Find(w.ctx, bson.D{{Key: "tenantID", Value: w.tenant}, {Key: "sessionID", Value: session}})
	require.NoError(w.t, err)
	var list []agentmsg.Message
	require.NoError(w.t, cur.All(w.ctx, &list))
	out := make([]string, 0, len(list))
	for i := range list {
		out = append(out, list[i].Text)
	}
	return out
}

func (w *world) reminders(t *taskmodel.Task) []*model.Reminder {
	w.t.Helper()
	list, err := reminder.Storage(reminderstore.NewMongoStorage(w.ses)).FindByTask(w.ctx, t.ID)
	require.NoError(w.t, err)
	return list
}
