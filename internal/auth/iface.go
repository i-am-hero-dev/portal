// Package auth provides user authentication and authorization.
package auth

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrUserNotFound          = errx.NotFound("user not found")
	ErrProviderAlreadyLinked = errx.Conflict("auth provider already linked to another account")
	ErrInvalidToken          = errx.Validation("invalid or expired token")
	ErrEmailRequired         = errx.Validation("email is required")
	ErrUnauthorized          = errx.Unauthorized("authentication required")
	// ErrEmailNotVerified: the provider did not vouch for the address. Signing
	// in with it would let anyone claim someone else's address (account
	// takeover through linking, or squatting it), so the sign-in is refused.
	ErrEmailNotVerified = errx.Validation("your provider has not verified this email address; verify it there and try again")
	// ErrRateLimited: too many magic-link requests for this address or client.
	ErrRateLimited = errx.Validation("too many sign-in requests; wait a few minutes and try again")
	// ErrMagicLinkDeliveryUnavailable means the waiter could not be queued.
	ErrMagicLinkDeliveryUnavailable = errors.New("email sign-in is temporarily unavailable")
)

// AuthService defines the authentication business logic.
type AuthService interface {
	GenerateOAuthState(ctx context.Context, providerName string) (string, error)
	ValidateOAuthState(ctx context.Context, state string) (string, error)
	HandleOAuthCallback(ctx context.Context, providerName, code, state string) (*model.User, error)
	HandleMagicLinkRequest(ctx context.Context, email string) (string, error)
	HandleMagicLinkVerify(ctx context.Context, token string) (*model.User, error)
	LinkProvider(ctx context.Context, userID, providerName, code string) error
	// NewLinkState starts a provider link: a single-use state bound to this
	// user and provider (HERO-325).
	NewLinkState(ctx context.Context, userID, providerName string) (string, error)
	// ConsumeLinkState spends the state; missing, reused, expired or issued
	// to another user or provider is auth.ErrInvalidToken.
	ConsumeLinkState(ctx context.Context, userID, providerName, state string) error
	GetCurrentUser(ctx context.Context, userID string) (*model.User, error)
	// DisplayNames gives the names of these people by user id; who has none is left out.
	// It does not check who asks: pass only people whose name the reader may see.
	DisplayNames(ctx context.Context, ids []string) (map[string]string, error)
	UpdateProfile(ctx context.Context, userID string, input model.ProfileUpdate) (*model.User, error)
	FindOrCreateByEmail(ctx context.Context, email string) (*model.User, error)
	// GetLastSeen returns the user's last seen timestamp. Reads Redis first
	// (debounced value), falls back to MongoDB user.LastSeenAt. Returns nil
	// if the user has never been tracked (callers should use CreatedAt).
	GetLastSeen(ctx context.Context, userID string) (*time.Time, error)
}

// UserStorage defines the user persistence operations.
type UserStorage interface {
	FindByEmail(ctx context.Context, email string) (*model.User, error)
	FindByProvider(ctx context.Context, providerType, externalID string) (*model.User, error)
	FindByID(ctx context.Context, id string) (*model.User, error)
	FindByIDWithTenant(ctx context.Context, id string) (*model.User, error)
	// DisplayNames gives the names of these people by user id, in one read; who has none is left out.
	DisplayNames(ctx context.Context, ids []string) (map[string]string, error)
	Create(ctx context.Context, user *model.User) error
	AddProvider(ctx context.Context, userID string, provider model.AuthProvider) error
	SetTenantID(ctx context.Context, userID bson.ObjectID, tenantID string) error
	Update(ctx context.Context, user *model.User) error
	UpdateProfile(ctx context.Context, id string, update model.ProfileUpdate) error
	// UpdateLastSeen sets the user's lastSeenAt timestamp in MongoDB.
	UpdateLastSeen(ctx context.Context, userID string, timestamp time.Time) error
}

// Provider defines an OAuth/auth provider.
type Provider interface {
	Name() string
	AuthURL(state string) string
	Exchange(ctx context.Context, code string) (*ProviderUserInfo, *ProviderTokenPair, error)
}

// ProviderUserInfo holds user info returned by a provider.
type ProviderUserInfo struct {
	ExternalID string
	Email      string
	// EmailVerified is true only when the provider itself states the address
	// is verified. Linking to an existing account by email requires it.
	EmailVerified bool
	DisplayName   string
	AvatarURL     string
}

// EmailSender sends emails (e.g. magic link authentication).
type EmailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// ProviderTokenPair holds OAuth tokens from a provider.
type ProviderTokenPair struct {
	AccessToken  string
	RefreshToken string
	Expiry       string
}
