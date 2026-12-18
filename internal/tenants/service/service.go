// Package service is the tenant registry's business layer.
package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Service implements tenants.Service.
type Service struct {
	store  tenants.Storage
	timeFn func() time.Time
}

var _ tenants.Service = (*Service)(nil)

// New requires a storage.
func New(store tenants.Storage) (*Service, error) {
	if store == nil {
		return nil, errors.New("tenants service: storage is required")
	}
	return &Service{store: store, timeFn: utc.DefaultTimeFn()}, nil
}

// EnsurePersonal makes the personal tenant of the user with this hex id. An id
// that is not a user id is a validation error: a tenant must never be made
// for a malformed key.
func (s *Service) EnsurePersonal(ctx context.Context, userID string) error {
	oid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return errx.Validation("user id is not valid")
	}
	return s.store.EnsurePersonal(ctx, oid, s.timeFn())
}

// Choices lists the tenants of a user for the switcher. The personal tenant
// comes first and is made on the spot when its record is missing (a sign-up
// whose tenant call failed, or an account older than the registry that the
// migration has not reached), so every real user always has at least it.
func (s *Service) Choices(ctx context.Context, userID string) ([]tenants.Choice, error) {
	uid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return nil, errx.Validation("user id is not valid")
	}
	members, err := s.store.MembershipsOf(ctx, uid)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 || members[0].TenantID != uid {
		if err = s.store.EnsurePersonal(ctx, uid, s.timeFn()); err != nil {
			return nil, err
		}
		if members, err = s.store.MembershipsOf(ctx, uid); err != nil {
			return nil, err
		}
	}
	ids := make([]bson.ObjectID, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.TenantID)
	}
	list, err := s.store.ByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[bson.ObjectID]model.Tenant, len(list))
	for _, t := range list {
		byID[t.ID] = t
	}
	out := make([]tenants.Choice, 0, len(members))
	for _, m := range members {
		t, ok := byID[m.TenantID]
		if !ok {
			continue // a membership whose tenant is gone is not offered
		}
		out = append(out, tenants.Choice{ID: t.TenantID(), Name: t.Name, Personal: t.Personal, Role: m.Role})
	}
	return out, nil
}

// IsMember reports whether the user belongs to the tenant. The personal tenant
// of a user is theirs by definition (its id is their id), so it needs no
// lookup: a single-tenant user costs the database nothing here.
func (s *Service) IsMember(ctx context.Context, tenantID, userID string) (bool, error) {
	tid, err := bson.ObjectIDFromHex(tenantID)
	if err != nil {
		return false, nil //nolint:nilerr // a malformed id names no tenant
	}
	uid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return false, nil //nolint:nilerr // a malformed id names no user
	}
	if tid == uid {
		return true, nil
	}
	_, err = s.store.MemberRole(ctx, tid, uid)
	if err == nil {
		return true, nil
	}
	if errx.HTTPStatus(err) == 404 {
		return false, nil
	}
	return false, err
}
