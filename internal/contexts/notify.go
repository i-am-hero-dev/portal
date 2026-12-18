package contexts

import (
	"context"

	"iamhero.dev/pkg/tenant"
)

// Notifier is told that a tenant's contexts changed: one was created,
// described, merged or deleted. The hub hands it to the live push (SSE) as
// gtd-changed, so an open /contexts page and the sidebar refresh when an
// agent changes the registry over MCP (HERO-320 review of HERO-319).
type Notifier func(tenantID string)

// SetNotifier installs the push; nil (the default) means no push.
func (s *Service) SetNotifier(n Notifier) { s.notify = n }

// changed notifies the caller's tenant, if a notifier is set.
func (s *Service) changed(ctx context.Context) {
	if s.notify == nil {
		return
	}
	if tid := tenant.Get(ctx); tid != "" {
		s.notify(tid)
	}
}
