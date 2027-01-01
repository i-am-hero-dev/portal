package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxWakePasses bounds how often Sync starts over because the task changed
// while it worked, or a step failed.
const maxWakePasses = 5

// maxWakeTime bounds how long a change of a task waits for its plan.
const maxWakeTime = 3 * time.Second

// maxTimerCall bounds one call to the scheduler, so that one without an answer
// leaves time for the other steps and for reading the task again.
const maxTimerCall = time.Second

// WakeTasks reads the tasks whose date the wake-ups follow.
type WakeTasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	// DeferredChecks lists the check tasks of all tenants that wait for a date.
	DeferredChecks(ctx context.Context, now time.Time) ([]*taskmodel.Task, error)
}

// Wakes keeps one one-time reminder per check task, at the task's defer date.
// The delivery reads the task again, so a wake-up that could not be removed
// sends nothing.
type Wakes struct {
	Reminders reminder.Storage
	Tasks     WakeTasks
	Scheduler reminder.Scheduler
	Log       *zap.Logger
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

func (w *Wakes) now() time.Time {
	if w.Clock == nil {
		return utc.Now()
	}
	return w.Clock()
}

// TaskChanged brings the wake-up in line with the stored task. A failure never
// fails the change; the next change or the next start of the hub repairs it.
func (w *Wakes) TaskChanged(ctx context.Context, taskID bson.ObjectID) {
	if err := w.sync(ctx, taskID); err != nil {
		logctx.L(ctx, w.Log).Warn("plan the wake-up of a check task", zap.String("taskID", taskID.Hex()), zap.Error(err))
	}
}

// Reconcile plans the wake-ups of all waiting check tasks. It runs when the
// hub starts, for dates set before this existed or while Temporal was away.
func (w *Wakes) Reconcile(ctx context.Context) error {
	list, err := w.Tasks.DeferredChecks(ctx, w.now())
	if err != nil {
		return fmt.Errorf("reconcile wake-ups: %w", err)
	}
	for _, t := range list {
		w.TaskChanged(tenant.Set(ctx, t.TenantID), t.ID)
	}
	logctx.L(ctx, w.Log).Info("wake-ups of check tasks reconciled", zap.Int("count", len(list)))
	return nil
}

// sync reads the task after its own writes as well: of two changes at once,
// the one that writes last sees the final date and plans that. A pass that
// failed is repeated.
func (w *Wakes) sync(ctx context.Context, taskID bson.ObjectID) error {
	// The caller may have just moved the task out of the areas it can see.
	// The change is stored, so the plan is made also when that caller hangs up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(areascope.With(ctx, nil)), maxWakeTime)
	defer cancel()
	var planned *time.Time
	var failed error
	for pass := range maxWakePasses {
		t, err := w.Tasks.FindByID(ctx, taskID)
		if err != nil && !errors.Is(err, task.ErrTaskNotFound) {
			return fmt.Errorf("read the task: %w", err)
		}
		var want *time.Time
		if err == nil {
			want = t.WakeAt()
		}
		if pass > 0 && failed == nil && same(want, planned) {
			return nil
		}
		failed, planned = w.plan(ctx, taskID, want), want
	}
	if failed != nil {
		return failed
	}
	return errors.New("the task kept changing")
}

// plan leaves the task with one wake-up at want, or none. The new one is
// started before the old ones are removed: a removal that fails, or never
// answers, cannot keep it back. An old one that stays sends nothing, because
// the delivery compares the dates.
func (w *Wakes) plan(ctx context.Context, taskID bson.ObjectID, want *time.Time) error {
	all, err := w.Reminders.FindByTask(ctx, taskID)
	if err != nil {
		return err
	}
	announced := false
	var old []bson.ObjectID
	for _, r := range all {
		switch {
		case r.Channel != model.ChannelWake:
		case want != nil && r.At.Equal(*want):
			announced = !r.Enabled || r.LastRunAt != nil
		default:
			old = append(old, r.ID)
		}
	}
	var failed error
	if want != nil && !announced && want.After(w.now()) {
		failed = w.start(ctx, taskID, *want)
	}
	for _, id := range old {
		failed = errors.Join(failed, w.remove(ctx, id))
	}
	return failed
}

func (w *Wakes) start(ctx context.Context, taskID bson.ObjectID, at time.Time) error {
	r := &model.Reminder{
		ID: model.WakeID(taskID, at), TenantID: tenant.MustGet(ctx), TaskID: taskID,
		Channel: model.ChannelWake, At: &at, Enabled: true, CreatedAt: w.now(),
	}
	if err := w.Reminders.Create(ctx, r); err != nil && !errors.Is(err, reminder.ErrReminderExists) {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, maxTimerCall)
	defer cancel()
	return w.Scheduler.Upsert(ctx, r) // does nothing when it is scheduled
}

func (w *Wakes) remove(ctx context.Context, id bson.ObjectID) error {
	call, cancel := context.WithTimeout(ctx, maxTimerCall)
	defer cancel()
	if err := w.Scheduler.Delete(call, id.Hex()); err != nil {
		return err
	}
	if err := w.Reminders.Delete(ctx, id); err != nil && !errors.Is(err, reminder.ErrReminderNotFound) {
		return err
	}
	return nil
}

func same(a, b *time.Time) bool {
	return a == b || (a != nil && b != nil && a.Equal(*b))
}
