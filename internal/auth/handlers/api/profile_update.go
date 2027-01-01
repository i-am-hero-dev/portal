package api

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// UpdateProfile handles PUT /auth/profile — partial profile update.
// Supports both JSON API responses and HTMX partial HTML responses.
func (h *Handler) UpdateProfile(c fiber.Ctx) error {
	userID := session.FromContext(c).Get(authmw.SessionKeyUserID).(string)

	input, err := parseProfileUpdate(c)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	user, err := h.svc.UpdateProfile(c.Context(), userID, input)
	if err != nil {
		var domainErr *errx.Error
		if errors.As(err, &domainErr) {
			switch domainErr.Kind() {
			case errx.KindValidation:
				return fiber.NewError(fiber.StatusUnprocessableEntity, domainErr.Error())
			case errx.KindNotFound:
				return fiber.NewError(fiber.StatusNotFound, domainErr.Error())
			}
		}
		logctx.L(c.Context(), h.log).Error("update profile failed", zap.String("userID", userID), zap.Error(err))
		return fiber.NewError(fiber.StatusInternalServerError, "failed to update profile")
	}

	// HTMX requests get partial HTML back; plain API gets JSON.
	if c.Get("HX-Request") == "true" {
		data := views.ProfileData{
			Email:              user.Email,
			DisplayName:        user.DisplayName,
			AvatarURL:          user.AvatarURL,
			Bio:                user.Bio,
			EmailNotifications: user.Preferences.EmailNotifications,
			DigestFrequency:    user.Preferences.DigestFrequency,
		}
		return renderTempl(c, views.ProfileFormSuccess(data))
	}

	return c.JSON(fiber.Map{"data": user})
}

// parseProfileUpdate extracts profile update fields from the request.
// Supports both JSON (API) and form-encoded (HTMX) content types.
func parseProfileUpdate(c fiber.Ctx) (model.ProfileUpdate, error) {
	// JSON content: decode directly.
	if c.Get("Content-Type") == "application/json" {
		var input model.ProfileUpdate
		if err := c.Bind().Body(&input); err != nil {
			return model.ProfileUpdate{}, err
		}
		return input, nil
	}

	// Form-encoded (HTMX): build ProfileUpdate from form values.
	// The profile form always pre-fills fields with current values, so all fields
	// are present on every submission. An empty value means the user cleared it.
	var input model.ProfileUpdate
	displayName := c.FormValue("displayName")
	input.DisplayName = &displayName
	bio := c.FormValue("bio")
	input.Bio = &bio
	avatar := c.FormValue("avatarURL")
	input.AvatarURL = &avatar

	emailNotif := c.FormValue("emailNotifications") == "on"
	digest := c.FormValue("digestFrequency")
	if digest == "" {
		digest = "none"
	}
	input.Preferences = &model.Preferences{
		EmailNotifications: emailNotif,
		DigestFrequency:    digest,
	}

	return input, nil
}
