package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	pushservice "iamhero.dev/internal/push/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Bounds of one sweep: the sweep is a background job, so it reads a bounded
// slice and the next run takes the rest.
const (
	maxCandidates = 500
	maxOpen       = 500
	// stallLookBack drops sessions silent for longer than this: they were
	// abandoned, and a stall notice about them is noise.
	stallLookBack = 24 * time.Hour
)

// Thresholds answers the per-project silence limit for one sweep.
type Thresholds interface {
	// Snapshot reads the limits once; the returned function is then pure.
	Snapshot(ctx context.Context) (func(tenantID, projectKey string) time.Duration, error)
}

// Owners finds the user a tenant's notices go to.
type Owners interface {
	OwnerOf(ctx context.Context, tenantID string) (string, error)
}

// Pusher sends a payload to every device of a person (push service) and
// reports how many devices took it: the push service returns no error for a
// person with no devices, so only Sent > 0 means the owner was reached.
type Pusher interface {
	DeliverToUser(ctx context.Context, userID string, p pushservice.Payload) (pushservice.Result, error)
	Enabled() bool
}

// holdsAt reads task holds for one tenant, which the sweep names explicitly:
// it runs across tenants and has no request context.
type holdsAt interface {
	TaskHolds(ctx context.Context, tenantID string, taskIDs []bson.ObjectID) (map[bson.ObjectID]taskmodel.Hold, error)
}

// machinesAt reads, for every tenant, when each machine's runner was last
// seen: tenant, then lower-case machine label.
type machinesAt interface {
	RunnersSeen(ctx context.Context) (map[string]map[string]time.Time, error)
}

// WatchdogConfig holds the dependencies of Watchdog.
type WatchdogConfig struct {
	// Hosted lists runner stalls or verifies a single claimed episode.
	Hosted     func(context.Context, time.Time, *model.Stall) ([]model.Stall, error)
	Stalls     agentevent.StallStorage
	Thresholds Thresholds
	Owners     Owners
	Push       Pusher
	// Holds confirms the task's claim is still the session's and that no
	// question to the owner is open before an episode opens (nil: the
	// hook-only estimate stands).
	Holds holdsAt
	// Machines tells whether the session's whole machine went quiet (nil:
	// not checked).
	Machines machinesAt
	Log      *zap.Logger
	// Now is the clock; nil means utc.Now.
	Now func() time.Time
}

// Watchdog estimates which sessions are stuck and records one episode, and
// one notification, per stall. It runs from a Temporal schedule in the waiter.
type Watchdog struct {
	cfg WatchdogConfig
	// opened is optional, see OnOpened.
	opened func(ctx context.Context, tenantID string)
}

// OnOpened sets what is told of each new episode.
func (w *Watchdog) OnOpened(f func(ctx context.Context, tenantID string)) { w.opened = f }

// NewWatchdog validates cfg and builds the watchdog.
func NewWatchdog(cfg WatchdogConfig) (*Watchdog, error) {
	if cfg.Stalls == nil || cfg.Thresholds == nil || cfg.Owners == nil || cfg.Push == nil || cfg.Log == nil {
		return nil, errors.New("agentevent: watchdog needs stalls, thresholds, owners, push and a logger")
	}
	if cfg.Now == nil {
		cfg.Now = utc.Now
	}
	return &Watchdog{cfg: cfg}, nil
}

// SweepResult counts what one run did.
type SweepResult struct{ Opened, Closed, Notified int }

// Sweep runs one pass: close episodes that ended, open episodes for newly
// stuck sessions, push the ones not pushed yet. Every step is idempotent, so
// a rerun, a retry or two overlapping runs change nothing the first did.
func (w *Watchdog) Sweep(ctx context.Context) (SweepResult, error) {
	var res SweepResult
	now := w.cfg.Now()
	// A failed source must not prevent delivery from the other. Each
	// notification is still checked under its own claim immediately before push.
	closed, closeErr := w.closeNoLonger(ctx, now)
	opened, openErr := w.openStuck(ctx, now)
	hosted, hostErr := w.openHosted(ctx, now)
	notified, notifyErr := w.notifyPending(ctx, now)
	res.Closed, res.Opened, res.Notified = closed, opened+hosted, notified
	return res, errors.Join(closeErr, openErr, hostErr, notifyErr)
}

func (w *Watchdog) openHosted(ctx context.Context, now time.Time) (int, error) {
	if w.cfg.Hosted == nil {
		return 0, nil
	}
	rows, err := w.cfg.Hosted(ctx, now, nil)
	if err != nil {
		return 0, err
	}
	opened := 0
	for i := range rows {
		rows[i].DetectedAt = w.cfg.Now()
		created, openErr := w.cfg.Stalls.OpenStall(ctx, &rows[i])
		if openErr != nil {
			return opened, openErr
		}
		if created {
			opened++
			w.tellOpened(ctx, rows[i].TenantID)
		}
	}
	return opened, nil
}

func (w *Watchdog) tellOpened(ctx context.Context, tenantID string) {
	if w.opened != nil {
		w.opened(ctx, tenantID)
	}
}

// openStuck records an episode for every silent holder the estimate calls stuck.
func (w *Watchdog) openStuck(ctx context.Context, now time.Time) (int, error) {
	limit, err := w.cfg.Thresholds.Snapshot(ctx)
	if err != nil {
		return 0, fmt.Errorf("read stuck limits: %w", err)
	}
	// The shortest limit a project may set bounds the query; the estimate
	// applies the project's own limit.
	silentBefore := now.Add(-time.Duration(model.MinStuckMinutes) * time.Minute)
	list, err := w.cfg.Stalls.SilentHolders(ctx, silentBefore, now.Add(-stallLookBack), maxCandidates)
	if err != nil {
		return 0, err
	}
	opened := 0
	held, err := w.heldBy(ctx, list)
	if err != nil {
		return 0, err
	}
	var seen map[string]map[string]time.Time
	if w.cfg.Machines != nil {
		if seen, err = w.cfg.Machines.RunnersSeen(ctx); err != nil {
			return 0, fmt.Errorf("read runners: %w", err)
		}
	}
	for i := range list {
		s := &list[i]
		after := limit(s.TenantID, model.ProjectKeyOf(s.TaskKey))
		if model.EstimateOf(s, now, after) != model.EstimateStuck {
			continue
		}
		// What is stored decides: a session that no longer holds the claim,
		// waits on an answer from the owner, or sits on a machine that is
		// gone is not stuck.
		var hold *taskmodel.Hold
		if h, ok := held[s.TenantID][*s.TaskID]; ok {
			hold = &h
		}
		if refine(model.EstimateStuck, s, hold, seen[s.TenantID][machineKey(s)], now) != model.EstimateStuck {
			continue
		}
		created, err := w.cfg.Stalls.OpenStall(ctx, &model.Stall{
			TenantID: s.TenantID, OwnerID: s.OwnerID, SessionID: s.SessionID, TaskID: *s.TaskID, TaskKey: s.TaskKey,
			LastEventAt: s.LastEventAt, DetectedAt: w.cfg.Now(), SilentFor: after, // now: a slow sweep would store it in the past of those who read by time
		})
		if err != nil {
			return opened, err
		}
		if created {
			opened++
			w.tellOpened(ctx, s.TenantID)
		}
	}
	return opened, nil
}

// heldBy reads the holds of the candidates' tasks, one query per tenant; nil
// when holds are not checked.
func (w *Watchdog) heldBy(ctx context.Context, list []model.Session) (map[string]map[bson.ObjectID]taskmodel.Hold, error) {
	if w.cfg.Holds == nil {
		return nil, nil
	}
	ids := map[string][]bson.ObjectID{}
	for i := range list {
		ids[list[i].TenantID] = append(ids[list[i].TenantID], *list[i].TaskID)
	}
	out := make(map[string]map[bson.ObjectID]taskmodel.Hold, len(ids))
	for tenantID, taskIDs := range ids {
		m, err := w.cfg.Holds.TaskHolds(ctx, tenantID, taskIDs)
		if err != nil {
			return nil, fmt.Errorf("read task holds: %w", err)
		}
		out[tenantID] = m
	}
	return out, nil
}
