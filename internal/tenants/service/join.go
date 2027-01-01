package service

import (
	"context"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/errx"
)

// LookInvite implements tenants.Inviter.
func (s *Service) LookInvite(ctx context.Context, token, userID string) (*tenants.InviteView, error) {
	_, view, err := s.look(ctx, token, userID)
	return view, err
}

// look reads the link and what it means for the user. Signed out is the zero
// user id: only a join decides for good, after the sign-in.
func (s *Service) look(ctx context.Context, token, userID string) (*model.Invite, *tenants.InviteView, error) {
	unknown := &tenants.InviteView{State: tenants.InviteUnknown}
	if !inviteToken.MatchString(token) {
		return nil, unknown, nil
	}
	var uid bson.ObjectID
	if userID != "" {
		var err error
		if uid, err = bson.ObjectIDFromHex(userID); err != nil {
			return nil, nil, errx.Validation("user id is not valid")
		}
	}
	inv, err := s.store.InviteByHash(ctx, hashToken(token))
	if errx.HTTPStatus(err) == http.StatusNotFound {
		return nil, unknown, nil
	}
	if err != nil {
		return nil, nil, err
	}
	t, err := s.store.Get(ctx, inv.TenantID)
	if errx.HTTPStatus(err) == http.StatusNotFound {
		return nil, unknown, nil
	}
	if err != nil {
		return nil, nil, err
	}
	view := &tenants.InviteView{TenantID: t.TenantID(), TenantName: t.Name, InviterID: inv.CreatedBy.Hex(), ExpiresAt: inv.ExpiresAt}
	if userID != "" {
		member, err := s.IsMember(ctx, view.TenantID, userID)
		if err != nil {
			return nil, nil, err
		}
		if member {
			view.State = tenants.InviteMember
			return inv, view, nil
		}
	}
	switch {
	case inv.OpenFor(uid, s.timeFn()):
		view.State = tenants.InviteOpen
		return inv, view, nil
	case inv.TakenFor(uid):
		return inv, &tenants.InviteView{State: tenants.InviteUsed}, nil
	}
	return inv, &tenants.InviteView{State: tenants.InviteExpired}, nil
}

// Join implements tenants.Inviter. Taking the link is the decision: from that
// write on nobody else can take it and the owner cannot revoke it. The two
// writes after it only carry the decision out, so a hub that dies between them
// leaves nothing to take back, and pressing Join again finishes the rest.
func (s *Service) Join(ctx context.Context, token, userID string) (*tenants.InviteView, error) {
	uid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return nil, errx.Unauthorized("sign in to join")
	}
	inv, view, err := s.look(ctx, token, userID)
	if err != nil {
		return nil, err
	}
	now := s.timeFn()
	switch {
	case view.State == tenants.InviteMember && inv.JoinedAt == nil && inv.UsedBy != nil && *inv.UsedBy == uid:
		// The last try stopped right before this. For the person it is a join like any other.
		if err = s.store.CloseInvite(ctx, inv.ID, now); err != nil {
			return nil, err
		}
		view.State = tenants.InviteOpen
		s.tellMembers(ctx, view.TenantID)
		return view, nil
	case view.State != tenants.InviteOpen:
		return view, nil
	}
	if err = s.store.TakeInvite(ctx, inv.ID, uid, now); err != nil {
		if errx.HTTPStatus(err) == http.StatusNotFound { // somebody was faster, or it was revoked
			_, view, err = s.look(ctx, token, userID)
			if err == nil && view.State == tenants.InviteOpen {
				view = &tenants.InviteView{State: tenants.InviteUsed}
			}
			return view, err
		}
		return nil, err
	}
	if err = s.store.AddMember(ctx, inv.TenantID, uid, now); err != nil {
		return nil, err
	}
	if err = s.store.CloseInvite(ctx, inv.ID, now); err != nil {
		return nil, err
	}
	s.tellMembers(ctx, view.TenantID)
	return view, nil
}
