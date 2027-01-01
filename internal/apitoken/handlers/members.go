package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/views"
)

// SetMembers shows the owner of a shared tenant the other members' keys. names
// gives the members' names by user id.
func (h *Handler) SetMembers(keys apitoken.MemberKeys, names func(ctx context.Context) (map[string]string, error)) {
	h.members, h.memberNames = keys, names
}

func (h *Handler) loadMembers(ctx context.Context, data *views.TokensPageData) error {
	if h.members == nil {
		return nil
	}
	keys, err := h.members.MemberKeys(ctx)
	if err != nil || len(keys) == 0 {
		return err
	}
	names, err := h.memberNames(ctx)
	if err != nil {
		return err
	}
	for i := range keys {
		name := names[keys[i].PersonID]
		if name == "" {
			name = "former member"
		}
		data.MemberKeys = append(data.MemberKeys, views.MemberKeyRow{MemberKey: keys[i], Member: name})
	}
	return nil
}

func (h *Handler) revokeMemberForm(c fiber.Ctx) error {
	if h.members == nil {
		return apitoken.ErrTokenNotFound
	}
	notice := "The member's key is revoked."
	err := h.members.RevokeMemberKey(c.Context(), c.Params("id"))
	switch {
	case errors.Is(err, apitoken.ErrMemberKeyGone):
		// Revoked in another tab or by the member: the fresh list drops the row.
		notice = "That key was already revoked. The list is up to date now."
	case err != nil:
		return err
	}
	return h.panel(c, &views.TokensPageData{MemberNotice: notice})
}
