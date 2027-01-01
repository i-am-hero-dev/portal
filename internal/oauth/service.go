// Package oauth — service.go holds the rules: which redirect URIs a client
// may register, how a code is issued and how it is exchanged for a token.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// codeTTL is how long a code may wait for the token exchange.
const codeTTL = 5 * time.Minute

// Registration limits (HERO-265): POST /oauth/register needs no login, so it
// is bounded. Clients nobody approves expire after pendingClientTTL, and at
// most maxPendingClients of them exist at once.
const (
	pendingClientTTL  = 24 * time.Hour
	maxPendingClients = 1000
	maxClientName     = 60
	maxRedirectLen    = 2000
)

// Errors in OAuth terms (the handler maps them to "error" codes).
var (
	ErrInvalidRedirect = errx.Validation("redirect_uri must be https, or http on localhost")
	ErrInvalidGrant    = errx.Validation("invalid_grant")
	ErrInvalidClient   = errx.Validation("invalid_client")
	// ErrTooManyClients: the pending-client cap is reached; try again later.
	ErrTooManyClients = errx.Validation("too many unapproved clients registered, try again later")
)

// TokenMinter creates the API token handed out as the access token, and
// renews it with its refresh token (HERO-266).
type TokenMinter interface {
	CreateOAuth(ctx context.Context, in *apitoken.CreateInput, clientID string) (*apitoken.OAuthGrant, error)
	Refresh(ctx context.Context, refreshPlain, clientID string) (*apitoken.OAuthGrant, error)
}

// Service implements the flow.
type Service struct {
	store  Storage
	tokens TokenMinter
	log    *zap.Logger
}

// NewService creates the service.
func NewService(store Storage, tokens TokenMinter, log *zap.Logger) *Service {
	return &Service{store: store, tokens: tokens, log: log}
}

// Register stores a new public client (RFC 7591).
func (s *Service) Register(ctx context.Context, name string, redirectURIs []string) (*Client, error) {
	if len(redirectURIs) == 0 || len(redirectURIs) > 10 {
		return nil, ErrInvalidRedirect
	}
	for _, u := range redirectURIs {
		if len(u) > maxRedirectLen || !validRedirect(u) {
			return nil, ErrInvalidRedirect
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "MCP client"
	}
	if r := []rune(name); len(r) > maxClientName {
		name = string(r[:maxClientName])
	}
	pending, err := s.store.CountPending(ctx)
	if err != nil {
		return nil, err
	}
	if pending >= maxPendingClients {
		return nil, ErrTooManyClients
	}
	now := utc.Now()
	expires := now.Add(pendingClientTTL)
	c := &Client{ClientID: randomString(1), Name: name, RedirectURIs: redirectURIs, CreatedAt: now, ExpiresAt: &expires}
	if err := s.store.CreateClient(ctx, c); err != nil {
		return nil, err
	}
	logctx.L(ctx, s.log).Info("oauth client registered", zap.String("clientID", c.ClientID), zap.String("name", name))
	return c, nil
}

// Client checks clientID and redirectURI for an authorization request.
// The redirect must match a registered one exactly.
func (s *Service) Client(ctx context.Context, clientID, redirectURI string) (*Client, error) {
	c, err := s.store.FindClient(ctx, clientID)
	if err != nil {
		return nil, ErrInvalidClient
	}
	if !slices.Contains(c.RedirectURIs, redirectURI) {
		return nil, ErrInvalidRedirect
	}
	return c, nil
}

// IssueCode creates a code for the signed-in user (tenant in ctx) after
// they approved the client. challenge is the PKCE S256 code_challenge.
func (s *Service) IssueCode(ctx context.Context, c *Client, redirectURI, challenge string, areas []string) (string, error) {
	if len(challenge) < 43 || len(challenge) > 128 {
		return "", errx.Validation("code_challenge (S256) is required")
	}
	plain := randomString(2)
	code := &Code{
		Hash: hash(plain), ClientID: c.ClientID, RedirectURI: redirectURI,
		TenantID: tenant.MustGet(ctx), UserID: actor.Owner(ctx), CodeChallenge: challenge, ExpiresAt: utc.Now().Add(codeTTL),
		Areas: areas,
	}
	if err := s.store.CreateCode(ctx, code); err != nil {
		return "", err
	}
	// A user approved this client: keep it (clear the registration expiry).
	if err := s.store.MarkClientUsed(ctx, c.ClientID); err != nil {
		return "", err
	}
	return plain, nil
}

// Exchange trades a code + PKCE verifier for an access token: a new agent
// API token with write scope, named after the client, that expires and
// comes with a refresh token.
func (s *Service) Exchange(ctx context.Context, plainCode, verifier, clientID, redirectURI string) (*apitoken.OAuthGrant, error) {
	code, err := s.store.TakeCode(ctx, hash(plainCode))
	if err != nil {
		return nil, ErrInvalidGrant
	}
	if code.ClientID != clientID || code.RedirectURI != redirectURI || !pkceMatches(verifier, code.CodeChallenge) {
		return nil, ErrInvalidGrant
	}
	c, err := s.store.FindClient(ctx, clientID)
	if err != nil {
		return nil, ErrInvalidClient
	}
	tctx := tenant.Set(ctx, code.TenantID)
	// The token is its approver's; a code from before shared tenants has no
	// approver and its tenant was the person then.
	who := code.UserID
	if who == "" {
		who = code.TenantID
	}
	tctx = actor.WithOwner(actor.Set(tctx, actor.Actor{ID: who, Type: actor.TypeUser}), who)
	g, err := s.tokens.CreateOAuth(tctx, &apitoken.CreateInput{
		Name:      "MCP · " + c.Name,
		Scopes:    []string{tokenmodel.ScopeTasksWrite},
		ActorType: string(actor.TypeAgent),
		Areas:     code.Areas,
	}, clientID)
	if err != nil {
		return nil, fmt.Errorf("mint access token: %w", err)
	}
	logctx.L(ctx, s.log).Info("oauth token issued", zap.String("clientID", clientID))
	return g, nil
}

// Refresh renews an access token (grant_type=refresh_token). The refresh
// token is bound to the client it was issued to and works once.
func (s *Service) Refresh(ctx context.Context, refreshPlain, clientID string) (*apitoken.OAuthGrant, error) {
	g, err := s.tokens.Refresh(ctx, refreshPlain, clientID)
	if errors.Is(err, apitoken.ErrInvalidRefresh) {
		return nil, ErrInvalidGrant
	}
	if err != nil {
		return nil, fmt.Errorf("refresh access token: %w", err)
	}
	logctx.L(ctx, s.log).Info("oauth token refreshed", zap.String("clientID", clientID))
	return g, nil
}

// validRedirect: https anywhere, http only to loopback (native apps such
// as Claude Code listen on localhost). No fragments.
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

// pkceMatches checks base64url(SHA-256(verifier)) == challenge (RFC 7636).
func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// randomString returns n*128 bits of randomness as text (crypto/rand.Text
// never fails; it is 26 base32 characters per call).
func randomString(n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(rand.Text())
	}
	return b.String()
}
