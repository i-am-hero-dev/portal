package temporal

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	pushservice "iamhero.dev/internal/push/service"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// What a wake-up needs to reach its receivers.
type (
	// TenantPeople knows whose a tenant is and who belongs to it.
	TenantPeople interface {
		OwnerOf(ctx context.Context, tenantID string) (string, error)
		IsMember(ctx context.Context, tenantID, userID string) (bool, error)
	}
	// OwnerPush sends to all devices of a person.
	OwnerPush interface {
		DeliverToUser(ctx context.Context, userID string, p pushservice.Payload) (pushservice.Result, error)
	}
	// TaskWorkers finds the sessions that held tasks, and the project rules.
	TaskWorkers interface {
		WorkedOn(ctx context.Context, taskIDs []bson.ObjectID) ([]eventmodel.Session, error)
		ListRoutes(ctx context.Context) ([]eventmodel.Route, error)
	}
	// OnceSender queues a session message that a retry does not repeat.
	OnceSender interface {
		SendToSessionOnce(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*agentmsg.Message, error)
	}
	// WakeDelivery holds them; all are required.
	WakeDelivery struct {
		People  TenantPeople
		Push    OwnerPush
		Workers TaskWorkers
		Send    OnceSender
	}
)

// WithWakes turns on the messages about check tasks that can go on.
func (a *Activities) WithWakes(d WakeDelivery) *Activities {
	a.wakes = &d
	return a
}

// deliverWake tells the owner and the live sessions that worked on the checked
// tasks that t can go on. One that comes late is still sent: the task still
// waits. The task decides: a date that moved meanwhile sends nothing.
func (a *Activities) deliverWake(ctx context.Context, r *model.Reminder, t *taskmodel.Task, now time.Time) error {
	if at := t.WakeAt(); at == nil || r.At == nil || !at.Equal(*r.At) {
		return a.finish(ctx, r, now, model.StatusSkippedWake)
	}
	if a.wakes == nil {
		return a.record(ctx, r, now, "failed: wake-ups are not configured", true)
	}
	owner, err := a.wakeOwner(ctx, r, t)
	if err != nil {
		return err
	}
	told, gone, err := a.wakeSessions(ctx, r, t, now)
	if err != nil {
		return err
	}
	logctx.L(ctx, a.log).Info("check task woke up", zap.String("reminderID", r.ID.Hex()), zap.String("task", t.Key),
		zap.String("owner", owner), zap.Int("sessions", told), zap.Int("gone", gone))
	return a.finish(ctx, r, now, fmt.Sprintf("%s: owner %s; sessions told %d, gone %d", model.StatusSent, owner, told, gone))
}

// wakeOwner pushes to the owner's devices once and says what came of it. The
// right to push is taken first: a crash in between loses the push, and that is
// better than two.
func (a *Activities) wakeOwner(ctx context.Context, r *model.Reminder, t *taskmodel.Task) (string, error) {
	owner, err := a.wakes.People.OwnerOf(ctx, r.TenantID)
	if err != nil {
		return "", fmt.Errorf("find the owner: %w", err)
	}
	mine, err := a.reminders.ClaimOwner(ctx, r.ID)
	if err != nil {
		return "", err
	}
	if !mine {
		return "told before", nil
	}
	res, err := a.wakes.Push.DeliverToUser(ctx, owner, wakePayload(t))
	if err != nil {
		if relErr := a.reminders.ReleaseOwner(ctx, r.ID); relErr != nil {
			logctx.L(ctx, a.log).Warn("give back the right to tell the owner", zap.Error(relErr))
		}
		return "", fmt.Errorf("tell the owner: %w", err)
	}
	return fmt.Sprintf("on %d devices", res.Sent), nil
}

// wakeSessions sends one message to every live session that worked on a
// checked task and may hear about t.
func (a *Activities) wakeSessions(ctx context.Context, r *model.Reminder, t *taskmodel.Task, now time.Time) (told, gone int, err error) {
	list, err := a.wakes.Workers.WorkedOn(ctx, t.CheckedIDs())
	if err != nil || len(list) == 0 {
		return 0, 0, err
	}
	other, err := a.checksOtherProject(ctx, t)
	if err != nil {
		return 0, 0, err
	}
	routes, err := a.wakes.Workers.ListRoutes(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("read project rules: %w", err)
	}
	for i := range list {
		s := &list[i]
		live := s.HasLiveChannel(now)
		if live && s.OwnerID != "" {
			if live, err = a.wakes.People.IsMember(ctx, r.TenantID, s.OwnerID); err != nil {
				return told, gone, fmt.Errorf("check membership: %w", err)
			}
		}
		// Working on the checked task shows a session belongs to that project,
		// not to the one of a check task elsewhere.
		if live && other && !eventmodel.MayHear(eventmodel.ProjectsOf(routes, s), s, t.ID, t.ProjectID) {
			live = false
		}
		if live {
			if live, err = a.wakeSession(actor.WithOwner(ctx, s.OwnerID), r, t, s.SessionID); err != nil {
				return told, gone, err
			}
		}
		if live {
			told++
			continue
		}
		gone++
		logctx.L(ctx, a.log).Info("wake-up: session skipped", zap.String("task", t.Key), zap.String("session", s.SessionID))
	}
	return told, gone, nil
}

// wakeSession reports false when the session closed between the lookup and the send.
func (a *Activities) wakeSession(ctx context.Context, r *model.Reminder, t *taskmodel.Task, sessionID string) (bool, error) {
	_, err := a.wakes.Send.SendToSessionOnce(ctx, r.MessageID(sessionID), sessionID, sessionText(t, wakeText(t)), SchedulerSender)
	var dom *errx.Error
	if errors.As(err, &dom) && (dom.Kind() == errx.KindConflict || dom.Kind() == errx.KindNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("tell session: %w", err)
	}
	return true, nil
}

// checksOtherProject reports whether t verifies a task of another project.
func (a *Activities) checksOtherProject(ctx context.Context, t *taskmodel.Task) (bool, error) {
	for _, id := range t.CheckedIDs() {
		c, err := a.tasks.FindByID(ctx, id)
		if errors.Is(err, task.ErrTaskNotFound) {
			continue // deleted since
		}
		if err != nil {
			return false, fmt.Errorf("read a checked task: %w", err)
		}
		if c.ProjectID != t.ProjectID {
			return true, nil
		}
	}
	return false, nil
}

func wakeText(t *taskmodel.Task) string {
	checked := t.Checked()
	keys := make([]string, 0, len(checked))
	for _, l := range checked {
		keys = append(keys, l.URL)
	}
	return fmt.Sprintf("The date this task waited for has come. It checks %s, and this session worked on that. "+
		"To do the check, claim %s first: another session may have got this message too.", strings.Join(keys, ", "), t.Key)
}

func wakePayload(t *taskmodel.Task) pushservice.Payload {
	page := "/"
	if taskkey.Valid(t.Key) {
		page = "/t/" + url.PathEscape(t.Key)
	}
	title := []rune(t.Title)
	if len(title) > 120 {
		title = append(title[:119], '…')
	}
	return pushservice.Payload{Title: t.Key + " can go on now", Body: string(title), URL: page, Tag: "wake-" + t.Key}
}
