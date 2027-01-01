package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	remindermocks "iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender"
	sendermocks "iamhero.dev/internal/reminder/sender/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// outcome is what one firing read and recorded.
type outcome struct {
	status  string
	failed  bool
	tenants []string
}

// run fires r once against its task tk (nil: deleted). mail expects what this firing sends.
func run(t *testing.T, r *model.Reminder, tk *taskmodel.Task, mail *sendermocks.EmailSender) (*outcome, error) {
	t.Helper()
	got := &outcome{}
	rs, tasks := remindermocks.NewStorage(t), taskmocks.NewStorage(t)
	rs.EXPECT().FindByID(mock.Anything, r.ID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.Reminder, error) {
		got.tenants = append(got.tenants, tenant.Get(ctx))
		return r, nil
	}).Once()
	rs.EXPECT().RecordRun(inTenant("u1"), r.ID, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, _ time.Time, status string, failed bool) {
			got.status, got.failed = status, failed
		}).Return(nil).Once()
	if r.Enabled {
		if tk == nil {
			tasks.EXPECT().FindByID(inTenant("u1"), r.TaskID).Return(nil, task.ErrTaskNotFound).Once()
		} else {
			tasks.EXPECT().FindByID(inTenant("u1"), r.TaskID).Return(tk, nil).Once()
		}
	}
	acts := NewActivities(rs, tasks, sender.New(mail, "https://iamhero.dev"), zap.NewNop())
	err := acts.Deliver(context.Background(), FireInput{ReminderID: r.ID.Hex(), TenantID: "u1"})
	return got, err
}

// mailTo is a mailer that expects one mail to the reminder's address.
func mailTo(t *testing.T, err error) *sendermocks.EmailSender {
	t.Helper()
	mail := sendermocks.NewEmailSender(t)
	mail.EXPECT().Send(mock.Anything, "me@example.com", mock.Anything, mock.Anything).Return(err).Once()
	return mail
}

func newReminder() *model.Reminder {
	return &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelEmail, Target: "me@example.com", Enabled: true}
}

func TestDeliver(t *testing.T) {
	open := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", Status: "todo"}

	// A mailer without an expectation fails the test when anything is sent.
	rs, err := run(t, newReminder(), open, mailTo(t, nil))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSent, rs.status)
	assert.Equal(t, []string{"u1"}, rs.tenants, "tenant from workflow input scopes storage")

	rs, err = run(t, newReminder(), &taskmodel.Task{Status: "done"}, sendermocks.NewEmailSender(t))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status)

	// A cancelled task is closed like a done one: no reminder either.
	rs, err = run(t, newReminder(), &taskmodel.Task{Status: "cancelled"}, sendermocks.NewEmailSender(t))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status)

	rs, err = run(t, newReminder(), nil, sendermocks.NewEmailSender(t))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDone, rs.status, "deleted task")

	off := newReminder()
	off.Enabled = false
	rs, err = run(t, off, open, sendermocks.NewEmailSender(t))
	require.NoError(t, err)
	assert.Equal(t, model.StatusSkippedDisable, rs.status)

	rs, err = run(t, newReminder(), open, mailTo(t, errors.New("smtp down")))
	require.Error(t, err, "returned so Temporal retries")
	assert.True(t, rs.failed)
	assert.Contains(t, rs.status, "smtp down")
}
