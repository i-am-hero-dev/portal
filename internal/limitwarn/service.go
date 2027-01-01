package limitwarn

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// lookBack is how far back the samples are read: the window is 7 days, plus a
// day of margin so a reset that moved a little still finds its first samples.
const lookBack = 8 * 24 * time.Hour

// Pusher sends one payload to all devices of a person; *push/service.Service.
type Pusher interface {
	NotifyUser(ctx context.Context, userID string, p service.Payload) error
	Enabled() bool
}

// Owners answers which user owns a tenant: the person warned about a runner
// that names no owner.
type Owners interface {
	OwnerOf(ctx context.Context, tenantID string) (string, error)
}

// RunnerLister lists the active runners of the person in ctx (the pages).
type RunnerLister interface {
	List(ctx context.Context) ([]*model.Runner, error)
}

// AllRunners lists every tenant's active runners (the sweep: the waiter has no
// session, so no tenant).
type AllRunners interface {
	ListAll(ctx context.Context) ([]*model.Runner, error)
}

// Service builds warnings from the stored samples and pushes them.
type Service struct {
	Runners RunnerLister // pages; nil in the waiter
	All     AllRunners   // the sweep; nil in the hub
	Samples claudelimits.Storage
	Pushes  PushStore
	Owners  Owners
	Push    Pusher
	Log     *zap.Logger
	// Now is the clock; nil means utc.Now (tests set it).
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return utc.Now()
}

// ofRunner is the warnings of one runner's profiles that exist and have one.
func (s *Service) ofRunner(ctx context.Context, r *model.Runner, now time.Time) ([]Warning, error) {
	var out []Warning
	for _, p := range r.Status.Profiles {
		if !p.Exists {
			continue
		}
		ss, err := s.Samples.History(ctx, r.TenantID, r.ID, p.Name, now.Add(-lookBack))
		if err != nil {
			return nil, fmt.Errorf("read samples of a profile: %w", err)
		}
		if w := Assess(ss, now); w != nil {
			w.RunnerID, w.Runner, w.Profile = r.ID.Hex(), r.Name, p.Name
			out = append(out, *w)
		}
	}
	return out, nil
}

// ForTenant is the warnings of the runners of the person in ctx, for the pages.
func (s *Service) ForTenant(ctx context.Context) ([]Warning, error) {
	rs, err := s.Runners.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runners: %w", err)
	}
	now := s.now()
	var out []Warning
	for _, r := range rs {
		ws, err := s.ofRunner(ctx, r, now)
		if err != nil {
			return nil, err
		}
		out = append(out, ws...)
	}
	return out, nil
}

// Sweep pushes the warnings that are due, for every tenant's runners. A
// profile whose check or push fails is logged and left for the next sweep (its
// push state is saved only after a push went out), so a failing profile never
// stops the others. It returns how many pushes it sent.
func (s *Service) Sweep(ctx context.Context) (int, error) {
	if !s.Push.Enabled() {
		return 0, nil // no devices can be reached; state is not saved, so nothing is lost
	}
	rs, err := s.All.ListAll(ctx)
	if err != nil {
		return 0, fmt.Errorf("list runners: %w", err)
	}
	now, sent := s.now(), 0
	for _, r := range rs {
		ws, err := s.ofRunner(ctx, r, now)
		if err != nil {
			logctx.L(ctx, s.Log).Warn("limit warning check failed", zap.String("runner", r.ID.Hex()), zap.Error(err))
			continue
		}
		for i := range ws {
			ok, err := s.pushOne(ctx, r, &ws[i], now)
			if err != nil {
				logctx.L(ctx, s.Log).Warn("limit warning push failed", zap.String("runner", r.ID.Hex()), zap.Error(err))
				continue
			}
			if ok {
				sent++
			}
		}
	}
	return sent, nil
}

// pushOne sends the warning when ShouldPush says so, at most once. The window's
// record is claimed first ("sending"), then the push goes out, then the record
// is marked "sent". A push that fails releases the claim, so the next sweep
// retries. A record that cannot be marked after a successful push stays
// "sending", which counts as pushed: the owner is never told twice for one
// window because of a database hiccup. It reports whether a push went out.
func (s *Service) pushOne(ctx context.Context, r *model.Runner, w *Warning, now time.Time) (bool, error) {
	tenantID := r.TenantID
	prev, err := s.Pushes.Get(ctx, tenantID, w.RunnerID, w.Profile)
	if err != nil {
		return false, fmt.Errorf("read last push: %w", err)
	}
	if !ShouldPush(prev, w) {
		return false, nil
	}
	owner := r.OwnerID
	if owner == "" { // paired before shared tenants
		if owner, err = s.Owners.OwnerOf(ctx, tenantID); err != nil {
			return false, fmt.Errorf("find the owner: %w", err)
		}
	}
	claim := &PushState{Token: bson.NewObjectID().Hex(), State: StateSending, TenantID: tenantID, RunnerID: w.RunnerID, Profile: w.Profile, ResetsAt: w.ResetsAt, RunsOutAt: w.RunsOutAt, PushedAt: now.Truncate(time.Millisecond)} // the database keeps milliseconds
	won, err := s.Pushes.Claim(ctx, prev, claim)
	if err != nil {
		return false, fmt.Errorf("claim the push: %w", err)
	}
	if !won {
		return false, nil // another sweep took it
	}
	if err := s.Push.NotifyUser(ctx, owner, PayloadFor(w)); err != nil {
		if rerr := s.Pushes.Release(ctx, prev, claim); rerr != nil {
			logctx.L(ctx, s.Log).Warn("release a failed limit push claim", zap.Error(rerr))
		}
		return false, fmt.Errorf("send push: %w", err)
	}
	if err := s.Pushes.MarkSent(ctx, claim); err != nil {
		logctx.L(ctx, s.Log).Warn("mark a limit push as sent", zap.Error(err)) // still counted as pushed
	}
	return true, nil
}

// PayloadFor is the push: the estimate line, opening the runners page. The tag
// makes a later warning of the same profile replace this one on the device.
func PayloadFor(w *Warning) service.Payload {
	return service.Payload{
		Title: "Claude weekly limit may run out (estimate)",
		Body:  clip(w.TextOn(), 140),
		URL:   "/settings/runners",
		Tag:   "limit-" + w.RunnerID + "-" + w.Profile,
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
