package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"
)

// GitHub implements the Provider interface for GitHub OAuth.
type GitHub struct {
	cfg *oauth2.Config
}

// NewGitHub creates a new GitHub provider.
func NewGitHub(clientID, clientSecret, redirectURL string) *GitHub {
	return &GitHub{
		cfg: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Endpoint:     github.Endpoint,
			RedirectURL:  redirectURL,
			Scopes:       []string{"user:email"},
		},
	}
}

func (g *GitHub) Name() string { return "github" }

func (g *GitHub) AuthURL(state string) string {
	return g.cfg.AuthCodeURL(state)
}

func (g *GitHub) Exchange(ctx context.Context, code string) (info *UserInfo, tokens *TokenPair, err error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	token, err := g.cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, loginHTTP), code)
	if err != nil {
		return nil, nil, fmt.Errorf("github exchange: %w", err)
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

func (g *GitHub) fetchUser(ctx context.Context, accessToken string) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	if err != nil {
		return nil, fmt.Errorf("github user request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := loginHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github user fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("github user API error %d: %s", resp.StatusCode, body)
	}

	var ghUser struct {
		ID        int    `json:"id"`
		Login     string `json:"login"`
		Email     string `json:"email"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ghUser); err != nil {
		return nil, fmt.Errorf("github user decode: %w", err)
	}

	displayName := ghUser.Name
	if displayName == "" {
		displayName = ghUser.Login
	}

	return &UserInfo{
		ExternalID: strconv.Itoa(ghUser.ID),
		Email:      ghUser.Email,
		// GET /user returns the PUBLIC profile email, and GitHub only lets a
		// verified address be made public, so a non-empty value is verified.
		EmailVerified: ghUser.Email != "",
		DisplayName:   displayName,
		AvatarURL:     ghUser.AvatarURL,
	}, nil
}
