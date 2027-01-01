package service

import (
	"context"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
)

var _ tenants.Leaver = (*Service)(nil)

// OnLeave adds somebody to tell that a membership ended. The end is stored
// already, so f cannot refuse it.
func (s *Service) OnLeave(f func(ctx context.Context, tenantID, userID string)) {
	s.left = append(s.left, f)
}

// Leave implements tenants.Leaver.
func (s *Service) Leave(ctx context.Context, tenantID, userID string) error {
	notIn := errx.Forbidden("You are not a member of this tenant")
	tid, terr := bson.ObjectIDFromHex(tenantID)
	uid, uerr := bson.ObjectIDFromHex(userID)
	if terr != nil || uerr != nil {
		return notIn
	}
	if tid == uid {
		return errx.Forbidden("Your personal tenant is yours alone: you cannot leave it")
	}
	role, err := s.store.MemberRole(ctx, tid, uid)
	if errx.HTTPStatus(err) == http.StatusNotFound {
		return notIn
	}
	if err != nil {
		return err
	}
	if role == model.RoleOwner {
		return errx.Forbidden("You own this tenant, so you cannot leave it")
	}
	return s.end(ctx, tid, uid, uid)
}

// Remove implements tenants.Leaver.
func (s *Service) Remove(ctx context.Context, tenantID, ownerID, memberID string) error {
	t, owner, err := s.ownedShared(ctx, tenantID, ownerID, "Only the owner of a shared tenant can remove people from it")
	if err != nil {
		return err
	}
	uid, err := bson.ObjectIDFromHex(memberID)
	if err != nil {
		return errx.NotFound("This person is not a member of the tenant")
	}
	if uid == owner {
		return errx.Forbidden("You own this tenant, so you cannot leave it")
	}
	return s.end(ctx, t.ID, uid, owner)
}

func (s *Service) end(ctx context.Context, tenantID, userID, by bson.ObjectID) error {
	if err := s.store.EndMembership(ctx, tenantID, userID, by, s.timeFn()); err != nil {
		return err
	}
	for _, f := range s.left {
		f(ctx, tenantID.Hex(), userID.Hex())
	}
	s.notify(userID.Hex())
	s.tellMembers(ctx, tenantID.Hex())
	return nil
}
