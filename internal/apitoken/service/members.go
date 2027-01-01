package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

var _ apitoken.MemberKeys = (*Service)(nil)

// SetTenantOwners lets the owner of a shared tenant revoke members' keys.
func (s *Service) SetTenantOwners(o apitoken.TenantOwners) { s.owners = o }

// SetMembers makes a key to a shared tenant work only while its maker belongs
// to the tenant.
func (s *Service) SetMembers(m apitoken.Members) { s.members = m }

// ofMember asks on every use: the keys of a person who left are revoked a
// moment later, and one made at that very moment must not work either. No
// answer is a no.
func (s *Service) ofMember(ctx context.Context, t *model.Token) bool {
	if s.members == nil || !t.InSharedTenant() {
		return true
	}
	ok, err := s.members.IsMember(ctx, t.TenantID, t.Person())
	if err != nil {
		logctx.L(ctx, s.log).Error("api token refused: membership not readable", zap.String("token", t.ID.Hex()), zap.Error(err))
		return false
	}
	return ok
}

// ownsShared reports whether the request is the signed-in owner of a shared
// tenant, without an area limit. A key never is: it must not revoke keys.
func (s *Service) ownsShared(ctx context.Context) (bool, error) {
	person, tid := actor.Person(ctx), tenant.MustGet(ctx)
	if s.owners == nil || person == "" || person == tid || areascope.From(ctx) != nil {
		return false, nil
	}
	owner, err := s.owners.OwnerOf(ctx, tid)
	if err != nil {
		return false, fmt.Errorf("owner of the tenant: %w", err)
	}
	return owner == person, nil
}

// MemberKeys implements apitoken.MemberKeys.
func (s *Service) MemberKeys(ctx context.Context) ([]apitoken.MemberKey, error) {
	if ok, err := s.ownsShared(ctx); err != nil || !ok {
		return nil, err
	}
	list, err := s.storage.FindActiveOfOthers(ctx, actor.Person(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]apitoken.MemberKey, 0, len(list))
	for _, t := range list {
		out = append(out, apitoken.MemberKey{ID: t.ID, KeyID: t.KeyID(), PersonID: t.UserID, Role: t.Role, Scopes: t.Scopes, ActorType: t.ActorType, Areas: t.Areas, Computer: t.Purpose == apitoken.PurposeComputer, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt})
	}
	return out, nil
}

// RevokeMemberKey implements apitoken.MemberKeys.
func (s *Service) RevokeMemberKey(ctx context.Context, id string) error {
	ok, err := s.ownsShared(ctx)
	if err != nil {
		return err
	}
	oid, idErr := bson.ObjectIDFromHex(id)
	if !ok || idErr != nil {
		return apitoken.ErrTokenNotFound
	}
	err = s.storage.RevokeOfOther(ctx, oid, actor.Person(ctx), s.timeFn())
	if errors.Is(err, apitoken.ErrTokenNotFound) {
		// Not found also means that another tenant was opened meanwhile, where
		// the key still works: only a key seen as revoked is called revoked.
		revoked, lerr := s.storage.IsRevokedOfOther(ctx, oid, actor.Person(ctx))
		if lerr != nil {
			return lerr
		}
		if revoked {
			return apitoken.ErrMemberKeyGone
		}
	}
	if err != nil {
		return err
	}
	s.noteChange(tenant.MustGet(ctx))
	logctx.L(ctx, s.log).Info("member's api token revoked by the tenant's owner", zap.String("token", id), zap.String("owner", actor.Person(ctx)))
	return nil
}
