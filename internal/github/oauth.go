package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/outcall"
)

var _ ghinstall.AppAPI = (*OAuthClient)(nil)

// OAuthClient is the App's OAuth client: it turns the code GitHub adds to
// the install callback into a user token and asks which installations that
// person can access. The token is used for these two calls and dropped.
type OAuthClient struct {
	clientID, clientSecret string
	WebURL, APIURL         string // https://github.com, https://api.github.com; tests use httptest
	http                   *http.Client
}

// NewOAuthClient needs the App's client ID and secret (vault).
func NewOAuthClient(clientID, clientSecret string) (*OAuthClient, error) {
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("github app: client id and secret are required")
	}
	return &OAuthClient{
		clientID: clientID, clientSecret: clientSecret,
		WebURL: "https://github.com", APIURL: "https://api.github.com",
		http: &http.Client{Timeout: 10 * time.Second, Transport: &outcall.Transport{Target: "github"}},
	}, nil
}

// AuthorizeURL sends a person to GitHub to authorise the App when the
// callback came without a code (e.g. opened from the App settings page);
// GitHub returns to the callback with code and state.
func (o *OAuthClient) AuthorizeURL(state string) string {
	return o.WebURL + "/login/oauth/authorize?client_id=" + url.QueryEscape(o.clientID) + "&state=" + url.QueryEscape(state)
}

// UserInstallations implements ghinstall.AppAPI.
func (o *OAuthClient) UserInstallations(ctx context.Context, code string) (string, []ghinstall.UserInstallation, error) {
	if code == "" {
		return "", nil, ghinstall.ErrBadCode
	}
	token, err := o.exchange(ctx, code)
	if err != nil {
		return "", nil, err
	}
	var user struct {
		Login string `json:"login"`
	}
	if err = o.get(ctx, token, "/user", &user); err != nil {
		return "", nil, err
	}
	var out []ghinstall.UserInstallation
	// 100 per page; ten pages is far more installations than a person has.
	for page := 1; page <= 10; page++ {
		var body struct {
			Installations []struct {
				ID      int64 `json:"id"`
				Account struct {
					Login string `json:"login"`
					Type  string `json:"type"`
				} `json:"account"`
			} `json:"installations"`
		}
		if err = o.get(ctx, token, fmt.Sprintf("/user/installations?per_page=100&page=%d", page), &body); err != nil {
			return "", nil, err
		}
		for _, in := range body.Installations {
			out = append(out, ghinstall.UserInstallation{
				ID: in.ID, AccountLogin: in.Account.Login, AccountType: in.Account.Type,
				IsOwner: o.isOwner(ctx, token, user.Login, in.Account.Login, in.Account.Type),
			})
		}
		if len(body.Installations) < 100 {
			break
		}
	}
	return user.Login, out, nil
}

// exchange trades the one-time code for a user access token.
func (o *OAuthClient) exchange(ctx context.Context, code string) (string, error) {
	form := url.Values{"client_id": {o.clientID}, "client_secret": {o.clientSecret}, "code": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.WebURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := o.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("github token exchange: %w", err)
	}
	defer func() { _ = res.Body.Close() }() // read-only body; nothing to report
	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err = json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("decode github token: %w", err)
	}
	if body.AccessToken == "" {
		// bad_verification_code: expired or reused; the person retries.
		return "", ghinstall.ErrBadCode
	}
	return body.AccessToken, nil
}

// get calls the REST API with the user token and decodes JSON into v.
func (o *OAuthClient) get(ctx context.Context, token, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.APIURL+path, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := o.http.Do(req)
	if err != nil {
		return fmt.Errorf("github %s: %w", path, err)
	}
	defer func() { _ = res.Body.Close() }() // read-only body; nothing to report
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("github %s: status %d", path, res.StatusCode)
	}
	if err = json.NewDecoder(res.Body).Decode(v); err != nil {
		return fmt.Errorf("decode github %s: %w", path, err)
	}
	return nil
}

// isOwner says whether the person may claim an installation on this account:
// a User installation on their own login, or an active admin of the
// organisation (GET /user/memberships/orgs/{org}). Fails closed: any error,
// including GitHub refusing the call because the App lacks the organisation
// "Members: read" permission, means "not owner". An org owner who hits that
// must grant the App that permission.
func (o *OAuthClient) isOwner(ctx context.Context, token, userLogin, account, accountType string) bool {
	if accountType != "Organization" {
		return strings.EqualFold(account, userLogin)
	}
	var m struct {
		State string `json:"state"`
		Role  string `json:"role"`
	}
	if err := o.get(ctx, token, "/user/memberships/orgs/"+url.PathEscape(account), &m); err != nil {
		return false
	}
	return m.State == "active" && m.Role == "admin"
}
