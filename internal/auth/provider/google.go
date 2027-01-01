package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Google implements the Provider interface for Google OAuth.
type Google struct {
	cfg *oauth2.Config
}

// NewGoogle creates a new Google provider.
func NewGoogle(clientID, clientSecret, redirectURL string) *Google {
	return &Google{
		cfg: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Endpoint:     google.Endpoint,
			RedirectURL:  redirectURL,
			Scopes:       []string{"openid", "email", "profile"},
		},
	}
}

func (g *Google) Name() string { return "google" }

func (g *Google) AuthURL(state string) string {
	return g.cfg.AuthCodeURL(state)
}

func (g *Google) Exchange(ctx context.Context, code string) (info *UserInfo, tokens *TokenPair, err error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	token, err := g.cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, loginHTTP), code)
	if err != nil {
		return nil, nil, fmt.Errorf("google exchange: %w", err)
	}

	userInfo, err := g.fetchUser(ctx, token.AccessToken)
	if err != nil {
		return nil, nil, err
	}

	tp := &TokenPair{
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
	}
	if !token.Expiry.IsZero() {
		tp.Expiry = token.Expiry.UTC().Format("2006-01-02T15:04:05Z")
	}

	return userInfo, tp, nil
}

func (g *Google) fetchUser(ctx context.Context, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v2/userinfo", nil)
	if err != nil {
		return nil, fmt.Errorf("google user request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := loginHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("google user fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("google user API error %d: %s", resp.StatusCode, body)
	}

	var gUser struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		// Google marks addresses it has not verified (e.g. Workspace aliases of
		// unmanaged domains); only a true value may be trusted.
		VerifiedEmail bool   `json:"verified_email"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gUser); err != nil {
		return nil, fmt.Errorf("google user decode: %w", err)
	}

	return &UserInfo{
		ExternalID:    gUser.ID,
		Email:         gUser.Email,
		EmailVerified: gUser.VerifiedEmail,
		DisplayName:   gUser.Name,
		AvatarURL:     gUser.Picture,
	}, nil
}
