package vault

import (
	"context"
	"fmt"
	"sync"
	"time"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Usage report limits. A proxy reports once a minute with its heartbeat, so
// 10 s between reports is generous; 500 uses per report covers a busy
// minute. Field caps keep a source token from writing large audit entries.
const (
	maxUsesPerReport = 500
	minReportGap     = 10 * time.Second
	seenUseTTL       = time.Hour
)

// usageGuard throttles reports per vault and drops uses already recorded
// (a proxy resends a batch when the reply was lost). In memory: one hub
// process; after a restart a repeat can at worst be recorded twice.
type usageGuard struct {
	mu   sync.Mutex
	last map[string]time.Time // vault id → last accepted report
	seen map[string]time.Time // vault|jti|status → when recorded
}

// admit reports whether vault may report now, and records the attempt.
func (g *usageGuard) admit(vault string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last == nil {
		g.last, g.seen = map[string]time.Time{}, map[string]time.Time{}
	}
	if t, ok := g.last[vault]; ok && now.Sub(t) < minReportGap {
		return false
	}
	g.last[vault] = now
	for k, t := range g.seen { // sweep: bounded by uses per hour
		if now.Sub(t) > seenUseTTL {
			delete(g.seen, k)
		}
	}
	return true
}

// fresh reports whether this use was not recorded before, and marks it.
func (g *usageGuard) fresh(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.seen[key]; ok {
		return false
	}
	g.seen[key] = now
	return true
}

// ReportUsage writes link uses from a proxy to the audit log. Everything in
// a use is reported by the proxy (the hub cannot check it), so the entry
// says so, and every field is capped.
func (s *Service) ReportUsage(ctx context.Context, token string, uses []Use) error {
	v, err := s.byToken(ctx, token)
	if err != nil {
		return err
	}
	if len(uses) > maxUsesPerReport {
		return errx.Validation(fmt.Sprintf("at most %d uses per report", maxUsesPerReport))
	}
	now := utc.Now()
	if !s.usage.admit(v.ID.Hex(), now) {
		return errx.Conflict("usage reported too often; send it with the next heartbeat")
	}
	for i := range uses {
		u := uses[i]
		u.JTI, u.Path, u.Task, u.User = trim(u.JTI, 64), trim(u.Path, 1024), trim(u.Task, 64), trim(u.User, 64)
		u.IP, u.UA = trim(u.IP, 64), trim(u.UA, 300)
		if !s.usage.fresh(fmt.Sprintf("%s|%s|%d", v.ID.Hex(), u.JTI, u.Status), now) {
			continue
		}
		// The proxy call has no session: the entry is written in the vault's
		// own tenant, not in no tenant at all (HERO-362).
		s.audit.Insert(tenant.Set(logctx.Detach(ctx), v.TenantID), &auditmodel.Audit{
			ObjectResource: "vault_file", ObjectAction: "open", ObjectID: v.ID.Hex(), UserID: u.User,
			To: map[string]any{"reportedBy": "proxy", "use": u},
		})
	}
	return nil
}
