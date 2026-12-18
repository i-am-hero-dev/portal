package service

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/tenant"
)

// NotifyUser pushes p to every device of one person, in whichever tenant the
// device was registered. It is how a notice about a task reaches its
// assignee: the task lives in one tenant, the person's phone may be
// registered in another (their personal one). It returns an error only when
// the device list cannot be read, so a retry never re-sends to devices that
// already got the push; a push service that fails is logged and counted.
func (s *Service) NotifyUser(ctx context.Context, userID string, p Payload) error {
	if !s.Enabled() {
		return nil // push is not configured on this server
	}
	subs, err := s.store.ListForUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}
	var res Result
	for _, sub := range subs {
		// One device at a time under its own tenant: a device the push
		// service reports as gone is forgotten within that tenant.
		one := s.dispatch(tenant.Set(ctx, sub.TenantID), []*model.Subscription{sub}, p)
		res.Sent += one.Sent
		res.Gone += one.Gone
		res.Failed += one.Failed
	}
	s.log.Info("user push", zap.String("tag", p.Tag), zap.Int("devices", len(subs)),
		zap.Int("sent", res.Sent), zap.Int("gone", res.Gone), zap.Int("failed", res.Failed))
	return nil
}
