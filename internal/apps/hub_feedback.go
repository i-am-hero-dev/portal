// Package apps — hub_feedback.go wires who counts as an iamhero developer
// for feedback over MCP (read every account's reports, reply).
package apps

import (
	"context"
	"fmt"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/feedback"
	"iamhero.dev/internal/live"
	"iamhero.dev/pkg/mg"
)

// setFeedbackDevelopers uses the same FEEDBACK_ADMIN_EMAILS allowlist as the
// Settings → Feedback page; the email comes from the token owner's user.
func setFeedbackDevelopers(svc *feedback.Service, cfg *config.Config, users auth.AuthService, hub *live.Hub) {
	// Open feedback pages refresh on a new report or reply (HERO-320).
	if hub != nil {
		svc.SetNotifier(func(tid string) { hub.Publish(tid, live.Message{Event: live.EventFeedbackChanged}) })
	}
	svc.SetDevelopers(cfg.Feedback.AdminEmails(), func(ctx context.Context, userID string) (string, error) {
		u, err := users.GetCurrentUser(ctx, userID)
		if err != nil {
			return "", err
		}
		return u.Email, nil
	})
}

// wireFeedback builds the feedback service.
func wireFeedback(ctx context.Context, ses *mg.Session, cfg *config.Config, users auth.AuthService, hub *live.Hub) (*feedback.Service, error) {
	svc := feedback.New(ses)
	if err := svc.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure feedback indexes: %w", err)
	}
	setFeedbackDevelopers(svc, cfg, users, hub)
	return svc, nil
}
