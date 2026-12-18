// Package service implements reminder management in the hub.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxRemindersPerTask keeps schedules per task bounded.
const maxRemindersPerTask = 10

// UserEmailLookup returns the signed-in user's email (default email target).
type UserEmailLookup func(ctx context.Context, userID string) (string, error)

var _ reminder.Service = (*Service)(nil)

// Service implements reminder.Service.
type Service struct {
	storage   reminder.Storage
	tasks     task.Service
	scheduler reminder.Scheduler // nil when Temporal is not connected
	userEmail UserEmailLookup
	log       *zap.Logger
	// telegramChat is the only allowed Telegram target; 0 = channel off.
	telegramChat int64
	// plans tells a tenant's plan; the Telegram channel is for owner-plan
	// tenants only (HERO-264). nil = nobody qualifies.
	plans PlanSource
	// sessions backs the "session" channel; nil = channel off.
	sessions SessionLookup
	notifier ChangeNotifier
}

// PlanSource tells which plan a tenant is on (the billing service).
type PlanSource interface {
	PlanOf(ctx context.Context, tenantID string) (billingmodel.Plan, error)
}

// WithPlanSource sets where the plan of a tenant comes from. Without it the
// Telegram channel is refused for everyone: the configured chat is the
// operator's own, so a stranger's reminder must never reach it.
func (s *Service) WithPlanSource(p PlanSource) *Service {
	s.plans = p
	return s
}

// WithTelegramChat turns on the telegram channel for one chat id.
func (s *Service) WithTelegramChat(chatID int64) *Service {
	s.telegramChat = chatID
	return s
}

// New creates the service. scheduler may be nil (reminders then refuse to
// be created with ErrSchedulerOff instead of silently never firing).
func New(storage reminder.Storage, tasks task.Service, scheduler reminder.Scheduler, userEmail UserEmailLookup, log *zap.Logger) (*Service, error) {
	if storage == nil || tasks == nil || userEmail == nil || log == nil {
		return nil, errors.New("reminder service: storage, tasks, userEmail and log are required")
	}
	return &Service{storage: storage, tasks: tasks, scheduler: scheduler, userEmail: userEmail, log: log}, nil
}

// Create validates the input, stores the reminder and creates its schedule.
// If scheduling fails the stored reminder is removed again.
func (s *Service) Create(ctx context.Context, in *reminder.CreateInput) (*model.Reminder, error) {
	if s.scheduler == nil {
		return nil, reminder.ErrSchedulerOff
	}
	t, err := s.tasks.GetByID(ctx, in.TaskID)
	if err != nil {
		return nil, err
	}
	existing, err := s.storage.FindByTask(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if len(existing) >= maxRemindersPerTask {
		return nil, reminder.ErrTooManyReminders
	}
	if in.Channel == model.ChannelSession {
		return s.createSession(ctx, t, in)
	}
	cron := strings.Join(strings.Fields(in.Cron), " ")
	if len(strings.Fields(cron)) != 5 {
		return nil, reminder.ErrInvalidCron
	}
	if len(in.Message) > 1000 {
		return nil, reminder.ErrMessageTooLong
	}
	target, err := s.resolveTarget(ctx, in.Channel, strings.TrimSpace(in.Target))
	if err != nil {
		return nil, err
	}
	r := &model.Reminder{
		TenantID: tenant.MustGet(ctx), TaskID: t.ID, Cron: cron, Channel: in.Channel,
		Target: target, Message: strings.TrimSpace(in.Message), Enabled: true, CreatedAt: utc.Now(),
	}
	if err := s.storage.Create(ctx, r); err != nil {
		return nil, err
	}
	if err := s.scheduler.Upsert(ctx, r); err != nil {
		if delErr := s.storage.Delete(ctx, r.ID); delErr != nil {
			s.log.Error("rollback reminder after schedule failure", zap.Error(delErr))
		}
		return nil, err
	}
	s.log.Info("reminder created", zap.String("task", t.Key), zap.String("cron", cron), zap.String("channel", r.Channel))
	return r, nil
}

// resolveTarget validates the channel and target; an empty email target
// defaults to the signed-in user's address.
func (s *Service) resolveTarget(ctx context.Context, channel, target string) (string, error) {
	switch channel {
	case model.ChannelEmail:
		// Only the tenant's own address: a free-text target would turn the
		// hub's mailer into a way to send mail to anybody (HERO-264).
		// The address of the person asking, not of the tenant (a shared tenant is not a user).
		addr, err := s.userEmail(ctx, actor.OwnerOr(ctx, tenant.MustGet(ctx)))
		if err != nil || addr == "" {
			return "", reminder.ErrInvalidTarget
		}
		if target != "" && !strings.EqualFold(target, addr) {
			return "", reminder.ErrInvalidTarget
		}
		if _, err := mail.ParseAddress(addr); err != nil {
			return "", reminder.ErrInvalidTarget
		}
		return addr, nil
	case model.ChannelWebhook:
		if err := safehttp.ValidateWebhookURL(target); err != nil {
			return "", reminder.ErrInvalidTarget
		}
		return target, nil
	case model.ChannelTelegram:
		// Always the configured chat: the target field is not trusted.
		if s.telegramChat == 0 {
			return "", reminder.ErrTelegramOff
		}
		// That chat is the operator's own, so only owner-plan tenants may
		// post to it (HERO-264). Refused as "not configured" for the rest.
		if s.plans == nil {
			return "", reminder.ErrTelegramOff
		}
		plan, err := s.plans.PlanOf(ctx, tenant.MustGet(ctx))
		if err != nil || plan != billingmodel.PlanOwner {
			return "", reminder.ErrTelegramOff
		}
		return strconv.FormatInt(s.telegramChat, 10), nil
	}
	return "", reminder.ErrInvalidChannel
}

// ListByTask lists a task's reminders (task lookup enforces access).
func (s *Service) ListByTask(ctx context.Context, taskID string) ([]*model.Reminder, error) {
	t, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.storage.FindByTask(ctx, t.ID)
}

// SetEnabled turns a reminder on (schedule created) or off (schedule removed).
func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (*model.Reminder, error) {
	if s.scheduler == nil {
		return nil, reminder.ErrSchedulerOff
	}
	r, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.storage.SetEnabled(ctx, r.ID, enabled); err != nil {
		return nil, err
	}
	r.Enabled = enabled
	if err := s.scheduler.Upsert(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

// Delete removes the schedule, then the reminder.
func (s *Service) Delete(ctx context.Context, id string) error {
	r, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if s.scheduler != nil {
		if err := s.scheduler.Delete(ctx, r.ID.Hex()); err != nil {
			return err
		}
	}
	if err := s.storage.Delete(ctx, r.ID); err != nil {
		return err
	}
	s.notify(r)
	return nil
}

// Reconcile recreates schedules of all enabled reminders. Failures are
// logged per reminder; one bad reminder must not stop the others.
func (s *Service) Reconcile(ctx context.Context) error {
	if s.scheduler == nil {
		return nil
	}
	all, err := s.storage.FindAllEnabled(ctx)
	if err != nil {
		return fmt.Errorf("reconcile reminders: %w", err)
	}
	for _, r := range all {
		if err := s.scheduler.Upsert(ctx, r); err != nil {
			s.log.Warn("reconcile reminder schedule", zap.String("reminderID", r.ID.Hex()), zap.Error(err))
		}
	}
	s.log.Info("reminder schedules reconciled", zap.Int("count", len(all)))
	return nil
}

func (s *Service) load(ctx context.Context, id string) (*model.Reminder, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, reminder.ErrReminderNotFound
	}
	r, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	// A reminder follows its task: an area-limited token gets "not found"
	// for reminders of tasks outside its areas (the task lookup is scoped).
	if err := areascope.CheckVia(ctx, func() error {
		_, err := s.tasks.GetByID(ctx, r.TaskID.Hex())
		return err
	}); err != nil {
		return nil, reminder.ErrReminderNotFound
	}
	return r, nil
}
