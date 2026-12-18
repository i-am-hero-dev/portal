package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// oneReminder is a reminder.Storage holding a single reminder.
type oneReminder struct {
	reminder.Storage
	r       *model.Reminder
	status  string
	failed  bool
	tenants []string
}

func (o *oneReminder) FindByID(ctx context.Context, _ bson.ObjectID) (*model.Reminder, error) {
	o.tenants = append(o.tenants, tenant.Get(ctx))
	return o.r, nil
}

func (o *oneReminder) RecordRun(_ context.Context, _ bson.ObjectID, _ time.Time, status string, failed bool) error {
	o.status, o.failed = status, failed
	return nil
}

// oneTask is a task.Storage holding a single task.
type oneTask struct {
	task.Storage
	t *taskmodel.Task
}

func (o *oneTask) FindByID(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	if o.t == nil {
		return nil, task.ErrTaskNotFound
	}
	return o.t, nil
}

type fakeEmail struct {
	to  []string
	err error
}

func (f *fakeEmail) Send(_ context.Context, to, _, _ string) error {
	f.to = append(f.to, to)
	return f.err
}

func run(t *testing.T, r *model.Reminder, tk *taskmodel.Task, mail *fakeEmail) (*oneReminder, error) {
	t.Helper()
	rs := &oneReminder{r: r}
	acts := NewActivities(rs, &oneTask{t: tk}, sender.New(mail, "https://iamhero.dev"), zap.NewNop())
	err := acts.Deliver(context.Background(), FireInput{ReminderID: r.ID.Hex(), TenantID: "u1"})
	return rs, err
}

func newReminder() *model.Reminder {
	return &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelEmail, Target: "me@example.com", Enabled: true}
}

func TestDeliver(t *testing.T) {
	open := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", Status: "todo"}

	mail := &fakeEmail{}
	rs, err := run(t, newReminder(), open, mail)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSent, rs.status)
	assert.Equal(t, []string{"me@example.com"}, mail.to)
	assert.Equal(t, []string{"u1"}, rs.tenants, "tenant from workflow input scopes storage")

	mail = &fakeEmail{}
	rs, err = run(t, newReminder(), &taskmodel.Task{Status: "done"}, mail)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status)
	assert.Empty(t, mail.to)

	// A cancelled task is closed like a done one: no reminder either.
	mail = &fakeEmail{}
	rs, err = run(t, newReminder(), &taskmodel.Task{Status: "cancelled"}, mail)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status)
	assert.Empty(t, mail.to)

	rs, err = run(t, newReminder(), nil, mail)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status, "deleted task")

	off := newReminder()
	off.Enabled = false
	rs, err = run(t, off, open, mail)
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDisable, rs.status)

	mail = &fakeEmail{err: errors.New("smtp down")}
	rs, err = run(t, newReminder(), open, mail)
	require.Error(t, err, "returned so Temporal retries")
	assert.True(t, rs.failed)
	assert.Contains(t, rs.status, "smtp down")
}
