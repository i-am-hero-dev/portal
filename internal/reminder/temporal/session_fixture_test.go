package temporal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	remindermocks "iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender"
	sendermocks "iamhero.dev/internal/reminder/sender/mocks"
	"iamhero.dev/internal/reminder/temporal/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func liveSession(id, name, cwd string, seen time.Time) eventmodel.Session {
	return eventmodel.Session{SessionID: id, Name: name, Cwd: cwd, Machine: "mac", ChannelSeenAt: &seen}
}

// sessionRig fires one session reminder of the tenant u1. A call that a test did not ask for
// with one of the methods below, or on a mock, fails it.
type sessionRig struct {
	r     *model.Reminder
	task  *taskmodel.Task
	store *remindermocks.Storage
	dir   *mocks.SessionDirectory
	send  *mocks.SessionSender
	acts  *Activities
	now   time.Time
	// status and disabled are what the storage was last asked to write.
	status   string
	disabled int
}

func newRig(t *testing.T, r *model.Reminder) *sessionRig {
	t.Helper()
	g := &sessionRig{
		r: r, task: &taskmodel.Task{ID: r.TaskID, Key: "DEMO-7", Title: "Nightly import", Status: "todo"}, now: utc.Now(),
		store: remindermocks.NewStorage(t), dir: mocks.NewSessionDirectory(t), send: mocks.NewSessionSender(t),
	}
	g.store.EXPECT().FindByID(inTenant("u1"), r.ID).Return(r, nil)
	tasks := taskmocks.NewStorage(t)
	tasks.EXPECT().FindByID(inTenant("u1"), r.TaskID).Return(g.task, nil).Maybe() // a run one is not read again
	// The mailer expects nothing: a session message is never mailed.
	g.acts = NewActivities(g.store, tasks, sender.New(sendermocks.NewEmailSender(t), "https://iamhero.dev"), zap.NewNop()).
		WithSessions(g.dir, g.send).WithClock(func() time.Time { return g.now })
	return g
}

// lists is what the lookup of recent sessions returns, asked at the rig's clock.
func (g *sessionRig) lists(sessions ...eventmodel.Session) *mocks.SessionDirectory_RecentSessions_Call {
	since := mock.MatchedBy(func(at time.Time) bool { return at.Equal(g.now.Add(-agentevent.RecentSessionsWindow)) })
	return g.dir.EXPECT().RecentSessions(inTenant("u1"), since, agentevent.MaxRecentSessions).Return(sessions, nil)
}

func (g *sessionRig) routes(routes ...eventmodel.Route) {
	g.dir.EXPECT().ListRoutes(inTenant("u1")).Return(routes, nil).Once()
}

// records expects one write of a run's result, which answers err.
func (g *sessionRig) records(err error) {
	at := mock.MatchedBy(func(at time.Time) bool { return at.Equal(g.now) })
	g.store.EXPECT().RecordRun(inTenant("u1"), g.r.ID, at, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, _ time.Time, status string, _ bool) { g.status = status }).Return(err).Once()
}

func (g *sessionRig) disables() {
	g.store.EXPECT().Disable(inTenant("u1"), g.r.ID).Run(func(context.Context, bson.ObjectID) { g.disabled++ }).Return(nil).Once()
}

// sends expects one message to the session, which answers err.
func (g *sessionRig) sends(sessionID string, err error) {
	g.send.EXPECT().SendToSession(inTenant("u1"), sessionID, mock.Anything, SchedulerSender).Return(&agentmsg.Message{}, err).Once()
}

// stored makes the reminder read as the storage holds it after its recorded and disabled run.
func (g *sessionRig) stored() { g.r.LastRunAt, g.r.LastStatus, g.r.Enabled = &g.now, g.status, false }

func (g *sessionRig) fire(t *testing.T) {
	t.Helper()
	require.NoError(t, g.acts.Deliver(context.Background(), FireInput{ReminderID: g.r.ID.Hex(), TenantID: "u1"}))
}
