// Package main — signupnotice.go registers the owner's "new user" notice: a
// push to the owner's devices and an email with the sign-up details. The
// mail goes as an email.send.requested event (the hub's SMTP handler sends
// it), so the waiter needs no SMTP credentials.
package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth"
	authstore "iamhero.dev/internal/auth/storage"
	"iamhero.dev/internal/event"
	pushwiring "iamhero.dev/internal/push/wiring"
	"iamhero.dev/internal/signupnotice"
	"iamhero.dev/pkg/mg"
)

// wireSignupNotice registers the workflow. Owners are FEEDBACK_ADMIN_EMAILS;
// with none, the notice has nobody to tell and is not registered.
func wireSignupNotice(ctx context.Context, w worker.Worker, cfg *config.Config, ses *mg.Session, pub *event.WatermillPublisher, log *zap.Logger) error {
	owners := cfg.Feedback.AdminEmails()
	if len(owners) == 0 {
		// Loud in production: the owner expects to hear about new users.
		if !cfg.App.IsDevOrTest() {
			log.Warn("new user notice OFF in production: FEEDBACK_ADMIN_EMAILS is empty")
		} else {
			log.Info("new user notice off: FEEDBACK_ADMIN_EMAILS is empty")
		}
		return nil
	}
	a := &signupnotice.Activities{
		BaseURL: cfg.App.BaseURL, Owners: owners, Users: authstore.NewMongoStorage(ses, log),
		Mailer: auth.NewAsyncEmailSender(pub, log), Log: log.Named("signupnotice"),
	}
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return fmt.Errorf("new user notice push: %w", err)
	}
	if pushSvc.Enabled() {
		a.Pusher = pushSvc
	}
	signupnotice.Register(w, a)
	log.Info("new user notice registered", zap.Int("owners", len(owners)), zap.Bool("push", a.Pusher != nil))
	return nil
}
