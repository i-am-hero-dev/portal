package signupnotice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Users finds the owner's account by email, to push to its devices.
type Users interface {
	FindByEmail(ctx context.Context, email string) (*model.User, error)
}

// Pusher sends the "new user" push to one account's devices. It returns an
// error only when nothing was sent and a retry makes sense.
type Pusher interface {
	NewUser(ctx context.Context, tenantID, userID, email, country string) error
}

// Mailer sends one HTML email.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// Activities send the notice. Owners are the addresses in
// FEEDBACK_ADMIN_EMAILS: the people who already get feedback and rate-limit
// notices; each gets the push on their account's devices and the mail.
type Activities struct {
	// BaseURL is the public address of the hub (APP_BASE_URL); with it the
	// mail links to the new user's page on /admin. Empty: no link.
	BaseURL string
	Owners  []string
	Users   Users
	Pusher  Pusher // nil: push is not configured, only the mail goes
	Mailer  Mailer
	Log     *zap.Logger
}

// Push sends the push to every owner's devices. An owner address with no
// account here is skipped (nothing to push to); the mail still reaches it.
// Each owner is handled on its own: a failure for one is logged and does not
// fail the activity once another owner got the push, because a retry would
// push that owner again. With nobody pushed, the error is returned and
// Temporal retries.
func (a *Activities) Push(ctx context.Context, in *Input) error {
	if a.Pusher == nil {
		return nil
	}
	var lastErr error
	pushed := 0
	for _, owner := range a.Owners {
		err := a.pushOwner(ctx, owner, in)
		if errors.Is(err, errNoAccount) {
			continue
		}
		if err != nil {
			logctx.L(ctx, a.Log).Warn("new user push to one owner failed", zap.String("userID", in.UserID), zap.Error(err))
			lastErr = err
			continue
		}
		pushed++
	}
	if pushed == 0 {
		return lastErr
	}
	return nil
}

// errNoAccount: the owner address has no account here, or it is the new
// user itself (the owner's own first sign-in is no news).
var errNoAccount = errors.New("no owner account to push")

func (a *Activities) pushOwner(ctx context.Context, owner string, in *Input) error {
	u, err := a.Users.FindByEmail(ctx, owner)
	var de *errx.Error
	if errors.As(err, &de) && de.Kind() == errx.KindNotFound {
		return errNoAccount
	}
	if err != nil {
		return fmt.Errorf("find owner account: %w", err)
	}
	if u.TenantID == "" || u.IDHex() == in.UserID {
		return errNoAccount
	}
	return a.Pusher.NewUser(ctx, u.TenantID, in.UserID, in.Email, in.Signup.Country)
}

// Mail sends the details to every owner. Like Push, each owner is handled on
// its own: a failure is logged and fails the activity only when nobody got
// the mail, so a retry never mails an owner twice.
func (a *Activities) Mail(ctx context.Context, in *Input) error {
	var body bytes.Buffer
	if err := NoticeMail(in, adminUserURL(a.BaseURL, in.UserID)).Render(ctx, &body); err != nil {
		return fmt.Errorf("render new user mail: %w", err)
	}
	subject := headerSafe("iamhero: new user " + in.Email)
	var lastErr error
	sent := 0
	for _, owner := range a.Owners {
		if err := a.Mailer.Send(ctx, owner, subject, body.String()); err != nil {
			logctx.L(ctx, a.Log).Warn("new user mail to one owner failed", zap.String("userID", in.UserID), zap.Error(err))
			lastErr = fmt.Errorf("send new user mail: %w", err)
			continue
		}
		sent++
	}
	if sent == 0 && lastErr != nil {
		return lastErr
	}
	logctx.L(ctx, a.Log).Info("new user notice mailed", zap.String("userID", in.UserID), zap.Int("owners", sent))
	return nil
}

// headerSafe keeps a user-chosen value from adding mail headers: the email
// is validated at sign-in, but a subject line must never carry CR or LF.
func headerSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
