package ghinstall

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Service binds installations and answers which tenants own one.
type Service struct {
	store Storage
	api   AppAPI // nil when the App key is not configured
	// lending answers for the projects where an owner opened their connection.
	lending Lending
	members Members
	bound   func(ctx context.Context) error // optional, see OnBound
	log     *zap.Logger
}

// boundLimit keeps what runs after a binding from holding up its result: the
// person waits for that on the connect page.
const boundLimit = 10 * time.Second

// OnBound sets what runs after an installation was bound, with the tenant in
// ctx. Its error is only logged: the binding stands.
func (s *Service) OnBound(f func(ctx context.Context) error) { s.bound = f }

// New creates the service; api may be nil (Bind then fails with
// ErrNotConfigured, Tenants still works).
func New(store Storage, api AppAPI, lending Lending, members Members, log *zap.Logger) (*Service, error) {
	if store == nil || lending == nil || members == nil || log == nil {
		return nil, errors.New("ghinstall: storage, lending, members and logger are required")
	}
	return &Service{store: store, api: api, lending: lending, members: members, log: log}, nil
}

// Bind binds installationID to the tenant of ctx when the person who
// authorised the App (code from the callback) can access the installation.
func (s *Service) Bind(ctx context.Context, installationID int64, code string) (*Installation, error) {
	if s.api == nil {
		return nil, ErrNotConfigured
	}
	// The check runs in the background: the person may have left meanwhile.
	if ok, err := s.members.IsMember(ctx, tenant.MustGet(ctx), actor.OwnerOr(ctx, tenant.MustGet(ctx))); err != nil {
		return nil, fmt.Errorf("github install: membership: %w", err)
	} else if !ok {
		return nil, ErrNotMember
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
			logctx.L(ctx, s.log).Warn("github install: not owner or admin", zap.Int64("installation", installationID),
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
				logctx.L(ctx, s.log).Warn("github install: already bound to another tenant", zap.Int64("installation", installationID),
					zap.String("by", login), zap.String("tenant", tenant.MustGet(ctx)))
				return nil, ErrAlreadyBound
			}
		}
		in := &Installation{
			TenantID: tenant.MustGet(ctx), OwnerID: actor.OwnerOr(ctx, tenant.MustGet(ctx)), InstallationID: installationID,
			AccountLogin: ui.AccountLogin, AccountType: ui.AccountType, BoundBy: login, BoundAt: utc.Now(),
		}
		if err = s.store.Save(ctx, in); err != nil {
			return nil, err
		}
		logctx.L(ctx, s.log).Info("github install: bound", zap.Int64("installation", installationID),
			zap.String("account", ui.AccountLogin), zap.String("by", login), zap.String("tenant", in.TenantID))
		if s.bound != nil {
			after, cancel := context.WithTimeout(ctx, boundLimit)
			err = s.bound(after)
			cancel()
			if err != nil {
				logctx.L(ctx, s.log).Warn("github install: work after the binding", zap.String("tenant", in.TenantID), zap.Error(err))
			}
		}
		return in, nil
	}
	logctx.L(ctx, s.log).Warn("github install: no access", zap.Int64("installation", installationID),
		zap.String("by", login), zap.String("tenant", tenant.MustGet(ctx)))
	return nil, ErrNoAccess
}

// Tenants returns the tenants bound to the installation of a delivery, none
// when the person who connected it left the tenant.
func (s *Service) Tenants(ctx context.Context, installationID int64) ([]string, error) {
	if installationID == 0 {
		return nil, nil // not an App delivery: nobody receives it
	}
	in, err := s.find(ctx, installationID)
	if err != nil || in == nil {
		return nil, err
	}
	return []string{in.TenantID}, nil
}
