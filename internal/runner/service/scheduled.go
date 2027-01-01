package service

import (
	"cmp"
	"context"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ScheduledTasks is the task side of scheduled runs (HERO-286): the owner's
// approval of a template, and the due repeating tasks that have one.
type ScheduledTasks interface {
	ApproveRun(ctx context.Context, taskID string, a *taskmodel.RunApproval) error
	ScheduledRunTasks(ctx context.Context, now time.Time, limit int64) ([]*taskmodel.Task, error)
}

// SetScheduled enables scheduled runs: a repeating task with an approved
// template starts its run by itself once its defer date has come.
func (s *Runs) SetScheduled(t ScheduledTasks) { s.scheduled = t }

const (
	// scheduleEvery: a tenant's due tasks are looked up at most this often;
	// runners poll lease every few seconds.
	scheduleEvery = time.Minute
	// scheduleBatch caps the runs one look queues.
	scheduleBatch = 5
)

// scheduleClock remembers when each person of a tenant was last looked at. The hub may
// run more than once; a second hub looking too only finds the run queued
// already (one live run per task is a unique index).
type scheduleClock struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// scheduleKey: each person has a clock of their own, else one member's machine
// asking would put off the due tasks of another.
func scheduleKey(rn *model.Runner) string { return rn.TenantID + "/" + rn.Owner() }

func (c *scheduleClock) due(who string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		c.last = map[string]time.Time{}
	}
	if now.Sub(c.last[who]) < scheduleEvery {
		return false
	}
	c.last[who] = now
	return true
}

// approve records the owner's yes when the owner starts a run with a
// template (a scheduled run never approves itself,
// nor does one that an orchestrator started).
func (s *Runs) approve(ctx context.Context, r *model.Run) {
	if s.scheduled == nil || r.Template == "" || r.Scheduled || r.Slot != "" || r.Mode != model.ModeAuto {
		return
	}
	a := &taskmodel.RunApproval{By: r.Owner(), Template: r.Template, Version: r.TemplateVersion, Secrets: r.TemplateSecrets, Hosts: r.TemplateHosts, At: s.timeFn()}
	if err := s.scheduled.ApproveRun(ctx, r.TaskID.Hex(), a); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("record run approval", zap.String("task", r.TaskKey), zap.Error(err))
	}
}

// scheduleTimeout bounds one look; it runs beside the lease, not in it.
const scheduleTimeout = 30 * time.Second

// startQueueDue looks for due scheduled tasks of the runner's tenant in the
// background, so a slow look (Mongo, Temporal) never holds up the lease.
// A runner revoked since its token was checked gets nothing queued.
func (s *Runs) startQueueDue(ctx context.Context, rn *model.Runner) {
	if s.scheduled == nil || !s.schedule.due(scheduleKey(rn), s.timeFn()) {
		return
	}
	if err := s.stillActive(ctx, rn); err != nil {
		return
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scheduleTimeout)
		defer cancel()
		s.queueDue(bctx, rn.TenantID)
	}()
}

// queueDue queues the runs of the due scheduled tasks approved by the owner of
// the runner that asks (ctx names them). Called from
// lease: a run can only start when a runner asks for work anyway, so the
// schedule needs no timer of its own. Failures are logged; lease goes on.
func (s *Runs) queueDue(ctx context.Context, tenantID string) {
	now := s.timeFn()
	ctx = tenant.Set(ctx, tenantID)
	list, err := s.scheduled.ScheduledRunTasks(ctx, now, scheduleBatch)
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("scheduled runs", zap.Error(err))
		return
	}
	for _, t := range list {
		// One scheduled run per occurrence (each repeat is a new task): a
		// run that failed leaves the task todo, and must not be retried
		// every minute (HERO-286 review). The owner restarts it by hand.
		if prev, err := s.cfg.Runs.ListByTask(ctx, t.ID, 1); err != nil || len(prev) > 0 {
			continue
		}
		if why := s.scheduledBlock(ctx, t); why != "" {
			logctx.L(ctx, s.cfg.Log).Info("scheduled run waits", zap.String("task", t.Key), zap.String("why", why))
			continue
		}
		r, err := s.queue(ctx, t.ID.Hex(), model.ModeAuto, func(r *model.Run) { r.Scheduled = true })
		if err != nil {
			logctx.L(ctx, s.cfg.Log).Info("scheduled run not queued", zap.String("task", t.Key), zap.Error(err))
			continue
		}
		logctx.L(ctx, s.cfg.Log).Info("scheduled run queued", zap.String("task", t.Key), zap.String("run", r.ID.Hex()))
	}
}

// needsYes refuses a task whose template asks for secrets or hosts the owner has
// not approved on it: with an orchestrator nobody is there to say yes.
func (s *Runs) needsYes(ctx context.Context, t *taskmodel.Task) error {
	name, err := tags.RunTemplate(t)
	if err != nil || name == "" {
		return err
	}
	tpl, err := tags.FindTemplate(ctx, s.templates, tags.ProjectOf(t.Key), name)
	if err != nil || tpl == nil || len(tpl.Secrets)+len(tpl.Hosts) == 0 {
		return err
	}
	// As for scheduled runs, the yes counts for the machines of who gave it.
	if a := t.RunApproval; a.Covers(name, tpl.Secrets, tpl.Hosts) && cmp.Or(a.By, tenant.MustGet(ctx)) == caller(ctx) {
		return nil
	}
	return errx.Conflict("the owner has not approved the secrets or hosts of template " + name + " for this task: only they can start it the first time")
}

// scheduledBlock says why a due task may not start by itself ("" = it may):
// its template must still be the approved one, asking for nothing new.
func (s *Runs) scheduledBlock(ctx context.Context, t *taskmodel.Task) string {
	name, err := tags.RunTemplate(t)
	if err != nil {
		return err.Error()
	}
	if name == "" {
		return "no template: tag"
	}
	tpl, err := tags.FindTemplate(ctx, s.templates, tags.ProjectOf(t.Key), name)
	if err != nil {
		return err.Error()
	}
	if tpl != nil && !t.RunApproval.Covers(name, tpl.Secrets, tpl.Hosts) {
		return "template " + name + " now asks for secrets or hosts the owner has not approved: start it once by hand"
	}
	return ""
}
