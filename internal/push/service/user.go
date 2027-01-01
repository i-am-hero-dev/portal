package service

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// NotifyUser pushes p to every device of one person, in whichever tenant the
// device was registered. It is how a notice about a task reaches its
// assignee: the task lives in one tenant, the person's phone may be
// registered in another (their personal one). It returns an error only when
// the device list cannot be read, so a retry never re-sends to devices that
// already got the push; a push service that fails is logged and counted.
func (s *Service) NotifyUser(ctx context.Context, userID string, p Payload) error {
	_, err := s.DeliverToUser(ctx, userID, p)
	return err
}

// DeliverToUser is NotifyUser that also says what happened: Sent counts the
// devices that took the push, so a caller that must know the person was
// actually reached (zero devices, push off and all-failed all give Sent 0 and
// no error) can retry later instead of treating the push as delivered. Unknown
// counts devices that may have it: a retry could tell them twice.
func (s *Service) DeliverToUser(ctx context.Context, userID string, p Payload) (Result, error) {
	if !s.Enabled() {
		return Result{}, nil // push is not configured on this server
	}
	subs, err := s.store.ListForUser(ctx, userID)
	if err != nil {
		return Result{}, fmt.Errorf("list devices: %w", err)
	}
	var res Result
	for _, sub := range subs {
		// One device at a time under its own tenant: a device the push
		// service reports as gone is forgotten within that tenant.
		one := s.dispatch(tenant.Set(ctx, sub.TenantID), []*model.Subscription{sub}, p)
		res.Sent += one.Sent
		res.Gone += one.Gone
		res.Failed += one.Failed
		res.Unknown += one.Unknown
	}
	logctx.L(ctx, s.log).Info("user push", zap.String("tag", p.Tag), zap.Int("devices", len(subs)),
		zap.Int("sent", res.Sent), zap.Int("gone", res.Gone), zap.Int("failed", res.Failed))
	return res, nil
}
