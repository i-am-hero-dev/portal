package handlers_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	remindermocks "iamhero.dev/internal/reminder/mocks"
	remindermodel "iamhero.dev/internal/reminder/model"
	remindertemporal "iamhero.dev/internal/reminder/temporal"
	remtemporalmocks "iamhero.dev/internal/reminder/temporal/mocks"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Two deliveries of one message overlap with one start left today: one run, and
// the message ends as started, whichever of them finishes last.
func TestScheduledStart_OverlappingDeliveriesKeepTheSuccess(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("DEMO-1")
	ctx := tenant.Set(context.Background(), "alice")
	code, body := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["hands-on"],"startFolder":true}`, tok))
	require.Equal(t, http.StatusOK, code, body)
	active, err := e.store.FindActive(ctx)
	require.NoError(t, err)

	at := utc.Now()
	msg := &remindermodel.Reminder{
		ID: bson.NewObjectID(), TenantID: "alice", TaskID: tk.ID, Channel: remindermodel.ChannelSession, Message: "run the job", At: &at,
		Enabled: true, Machine: active[0].Name, Cwd: "/work/import", StartIfNone: true, StartBy: "alice",
	}
	var mu sync.Mutex
	var statuses []string // in the order they were recorded
	store := remindermocks.NewStorage(t)
	store.EXPECT().FindByID(inTenant("alice"), msg.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*remindermodel.Reminder, error) {
		cp := *msg
		return &cp, nil
	})
	store.EXPECT().RecordRun(inTenant("alice"), msg.ID, mock.Anything, mock.Anything, false).Run(func(_ context.Context, _ bson.ObjectID, _ time.Time, status string, _ bool) {
		mu.Lock()
		defer mu.Unlock()
		statuses = append(statuses, status)
	}).Return(nil)
	store.EXPECT().Disable(inTenant("alice"), msg.ID).Return(nil)
	stored := taskmocks.NewStorage(t)
	stored.EXPECT().FindByID(inTenant("alice"), tk.ID).Return(tk, nil)
	sessions := remtemporalmocks.NewSessionDirectory(t) // none is live, so none is sent to
	sessions.EXPECT().RecentSessions(inTenant("alice"), mock.Anything, agentevent.MaxRecentSessions).Return(nil, nil)
	plan := newLastSlot(t)
	acts := remindertemporal.NewActivities(store, stored, nil, zap.NewNop()).WithSessions(sessions, remtemporalmocks.NewSessionSender(t)).
		WithStarter(&service.ScheduledStart{Runs: lastRuns, Runners: e.store, Workflows: quietWorkflows(t), Plan: plan.store, Log: zap.NewNop(), Now: utc.Now})
	in := remindertemporal.FireInput{ReminderID: msg.ID.Hex(), TenantID: "alice"}

	slow := make(chan error, 1)
	go func() { slow <- acts.Deliver(context.Background(), in) }()
	<-plan.entered
	require.NoError(t, acts.Deliver(context.Background(), in))
	close(plan.open)
	require.NoError(t, <-slow)

	want := remindermodel.StatusStarted + active[0].Name
	require.Equal(t, []string{want, want}, statuses, "the delivery that lost finds the other's run")
	require.EqualValues(t, 1, plan.spent.Load())
	runs, err := lastRuns.ListByTask(ctxFor("alice"), tk.ID, 5)
	require.NoError(t, err)
	require.Len(t, runs, 1)
}
