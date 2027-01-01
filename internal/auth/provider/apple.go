package provider

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

// Apple implements the Provider interface for Apple Sign-In.
type Apple struct {
	cfg            *oauth2.Config
	teamID         string
	keyID          string
	privateKeyData []byte
	keys           *appleKeys // Apple's public keys, used to verify the id_token
}

// NewApple creates a new Apple provider.
func NewApple(clientID, teamID, keyID string, privateKeyData []byte, redirectURL string) *Apple {
	return &Apple{
		cfg: &oauth2.Config{
			ClientID: clientID,
			Endpoint: oauth2.Endpoint{ //nolint:gosec // G101: public Apple OAuth endpoint URLs, not credentials
				AuthURL:  "https://appleid.apple.com/auth/authorize",
				TokenURL: "https://appleid.apple.com/auth/token",
			},
			RedirectURL: redirectURL,
			Scopes:      []string{"name", "email"},
		},
		teamID:         teamID,
		keyID:          keyID,
		privateKeyData: privateKeyData,
		keys:           newAppleKeys(appleKeysURL),
	}
}

func (a *Apple) Name() string { return "apple" }

func (a *Apple) AuthURL(state string) string {
	return a.cfg.AuthCodeURL(state, oauth2.SetAuthURLParam("response_mode", "form_post"))
}

func (a *Apple) Exchange(ctx context.Context, code string) (info *UserInfo, tokens *TokenPair, err error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	clientSecret, err := a.generateClientSecret()
	if err != nil {
		return nil, nil, fmt.Errorf("apple client secret: %w", err)
	}

	// Apple requires client_secret as a JWT
	data := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {a.cfg.ClientID},
		"client_secret": {clientSecret},
		"redirect_uri":  {a.cfg.RedirectURL},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Endpoint.TokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, nil, fmt.Errorf("apple token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := loginHTTP.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("apple token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("apple token error: status %d", resp.StatusCode)
	}

	var tokenResp struct {
		IDToken      string `json:"id_token"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}

	if err = decodeJSON(resp.Body, &tokenResp); err != nil {
		return nil, nil, fmt.Errorf("apple token decode: %w", err)
	}

	// The token came straight from Apple's token endpoint over TLS, but the
	// signature is still checked against Apple's JWKS: the id_token is what
	// we trust for the identity (sub, email), so it must be proven genuine.
	claims, err := a.verifyIDToken(ctx, tokenResp.IDToken)
	if err != nil {
		return nil, nil, err
	}

	sub, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)

	userInfo := &UserInfo{
		ExternalID: sub,
		Email:      email,
		// Apple states whether it verified the address (relay addresses are).
		EmailVerified: claimBool(claims, "email_verified"),
	}

	tp := &TokenPair{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: tokenResp.RefreshToken,
	}
	if tokenResp.ExpiresIn > 0 {
		tp.Expiry = time.Now().UTC().Add(time.Duration(tokenResp.ExpiresIn) * time.Second).Format("2006-01-02T15:04:05Z")
	}

	return userInfo, tp, nil
}

func (a *Apple) generateClientSecret() (string, error) {
	block, _ := pem.Decode(a.privateKeyData)
	if block == nil {
		return "", fmt.Errorf("failed to decode PEM block")
	}

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("parse private key: %w", err)
	}

	now := time.Now().UTC()
	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": a.teamID,
		"iat": now.Unix(),
		"exp": now.Add(5 * time.Minute).Unix(),
		"aud": "https://appleid.apple.com",
		"sub": a.cfg.ClientID,
	})
	token.Header["kid"] = a.keyID

	return token.SignedString(key)
}
