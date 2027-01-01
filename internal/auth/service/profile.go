// Package service — profile.go reads and updates the signed-in user's profile.
package service

import (
	"context"
	"fmt"
	"net/url"
	"unicode/utf8"

	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// GetCurrentUser returns a user by ID.
func (s *Service) GetCurrentUser(ctx context.Context, userID string) (*model.User, error) {
	return s.storage.FindByID(ctx, userID)
}

// DisplayNames gives the names of these people by user id; who has none is left out.
// It does not check who asks: pass only people whose name the reader may see.
func (s *Service) DisplayNames(ctx context.Context, ids []string) (map[string]string, error) {
	return s.storage.DisplayNames(ctx, ids)
}

// UpdateProfile validates and applies partial profile updates, returning the updated user.
// Audit logs the change with before/after snapshots.
func (s *Service) UpdateProfile(ctx context.Context, userID string, input model.ProfileUpdate) (*model.User, error) {
	if err := validateProfileUpdate(input); err != nil {
		return nil, err
	}

	// Fetch current state for audit before-snapshot.
	before, err := s.storage.FindByIDWithTenant(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("fetch profile for update: %w", err)
	}

	if updateErr := s.storage.UpdateProfile(ctx, userID, input); updateErr != nil {
		return nil, fmt.Errorf("update profile: %w", updateErr)
	}

	after, err := s.storage.FindByIDWithTenant(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("fetch updated profile: %w", err)
	}

	// Fire-and-forget audit log with before/after state.
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		ObjectResource: "user",
		ObjectAction:   auditmodel.ActionUpdate,
		UserID:         userID,
		ObjectID:       userID,
		From:           before.WithoutProviderTokens(), // never persist sealed OAuth tokens in the audit log (HERO-354)
		To:             after.WithoutProviderTokens(),
	})

	logctx.L(ctx, s.log).Info("profile updated", zap.String("userID", userID))
	return after, nil
}

// validateProfileUpdate checks profile field constraints.
func validateProfileUpdate(input model.ProfileUpdate) error {
	if input.DisplayName != nil && utf8.RuneCountInString(*input.DisplayName) > MaxDisplayNameLength {
		return errx.Validation("display name must be 100 characters or fewer")
	}
	if input.Bio != nil && utf8.RuneCountInString(*input.Bio) > MaxBioLength {
		return errx.Validation("bio must be 500 characters or fewer")
	}
	if input.AvatarURL != nil && *input.AvatarURL != "" {
		if !isValidURL(*input.AvatarURL) {
			return errx.Validation("avatar URL must be a valid HTTP or HTTPS URL")
		}
	}
	if input.Preferences != nil {
		switch input.Preferences.DigestFrequency {
		case "daily", "weekly", "none", "":
			// valid
		default:
			return errx.Validation("digest frequency must be daily, weekly, or none")
		}
	}
	if input.Theme != nil && !model.IsValidTheme(*input.Theme) {
		return errx.Validation("theme must be system, light or dark")
	}
	if input.FocusArea != nil && utf8.RuneCountInString(*input.FocusArea) > 60 {
		return errx.Validation("area must be 60 characters or less")
	}
	return nil
}

// isValidURL checks whether a string is a valid HTTP(S) URL with a non-empty host.
// Uses net/url.Parse for proper validation instead of prefix matching.
func isValidURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}
