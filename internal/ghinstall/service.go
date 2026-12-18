package ghinstall

import (
	"context"
	"errors"

	"go.uber.org/zap"

	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Service binds installations and answers which tenants own one.
type Service struct {
	store Storage
	api   AppAPI // nil when the App key is not configured
	log   *zap.Logger
}

// New creates the service; api may be nil (Bind then fails with
// ErrNotConfigured, Tenants still works).
func New(store Storage, api AppAPI, log *zap.Logger) (*Service, error) {
	if store == nil || log == nil {
		return nil, errors.New("ghinstall: storage and logger are required")
	}
	return &Service{store: store, api: api, log: log}, nil
}

// Bind binds installationID to the tenant of ctx when the person who
// authorised the App (code from the callback) can access the installation.
func (s *Service) Bind(ctx context.Context, installationID int64, code string) (*Installation, error) {
	if s.api == nil {
		return nil, ErrNotConfigured
	}
	login, list, err := s.api.UserInstallations(ctx, code)
	if err != nil {
		return nil, err
	}
	for _, ui := range list {
		if ui.ID != installationID {
			continue
		}
		if !ui.IsOwner {
			s.log.Warn("github install: not owner or admin", zap.Int64("installation", installationID),
				zap.String("account", ui.AccountLogin), zap.String("by", login), zap.String("tenant", tenant.MustGet(ctx)))
			return nil, ErrNotAdmin
		}
		// First come, first served: the first owner to bind keeps the
		// installation. Without this check anyone with access to the same
		// installation (even the real owner's colleague with another iamhero
		// account) could steal the events of the repos it covers.
		bound, err := s.store.Tenants(ctx, installationID)
		if err != nil {
			return nil, err
		}
		for _, tid := range bound {
			if tid != tenant.MustGet(ctx) {
				s.log.Warn("github install: already bound to another tenant", zap.Int64("installation", installationID),
					zap.String("by", login), zap.String("tenant", tenant.MustGet(ctx)))
				return nil, ErrAlreadyBound
			}
		}
		in := &Installation{
			TenantID: tenant.MustGet(ctx), InstallationID: installationID,
			AccountLogin: ui.AccountLogin, AccountType: ui.AccountType, BoundBy: login, BoundAt: utc.Now(),
		}
		if err = s.store.Save(ctx, in); err != nil {
			return nil, err
		}
		s.log.Info("github install: bound", zap.Int64("installation", installationID),
			zap.String("account", ui.AccountLogin), zap.String("by", login), zap.String("tenant", in.TenantID))
		return in, nil
	}
	s.log.Warn("github install: no access", zap.Int64("installation", installationID),
		zap.String("by", login), zap.String("tenant", tenant.MustGet(ctx)))
	return nil, ErrNoAccess
}

// Tenants returns the tenants bound to the installation of a delivery.
func (s *Service) Tenants(ctx context.Context, installationID int64) ([]string, error) {
	if installationID == 0 {
		return nil, nil // not an App delivery: nobody receives it
	}
	return s.store.Tenants(ctx, installationID)
}
