package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

// ErrAppNoAccess: the App is not installed on the repo, or the
// installation is not bound to this tenant (HERO-116), or it lacks the
// permissions. The text goes to the "needs PR" flag (HERO-170).
var ErrAppNoAccess = errx.Forbidden("the iamhero GitHub App has no access to this repo")

// Installations says which tenants an installation is bound to.
type Installations interface {
	Tenants(ctx context.Context, installationID int64) ([]string, error)
}

// AppClient acts as the GitHub App itself (JWT signed with its private
// key): it mints repo-scoped installation tokens and opens pull requests.
// Used for branch delivery of agent runs (HERO-170); the token reaches the
// runner on the owner's machine and lives one hour.
type AppClient struct {
	appID  string
	key    *rsa.PrivateKey
	inst   Installations
	APIURL string // https://api.github.com; tests use httptest
	http   *http.Client
	now    func() time.Time
}

// NewAppClient parses the base64 PEM key from the vault.
func NewAppClient(appID, keyB64 string, inst Installations) (*AppClient, error) {
	if appID == "" || keyB64 == "" || inst == nil {
		return nil, errors.New("github app client: app id, private key and installations are required")
	}
	pem, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("github app key: not base64: %w", err)
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM(pem)
	if err != nil {
		return nil, fmt.Errorf("github app key: %w", err)
	}
	return &AppClient{appID: appID, key: key, inst: inst, APIURL: "https://api.github.com", http: &http.Client{Timeout: 15 * time.Second}, now: time.Now}, nil
}

// appJWT is the App's own token (10 minutes, backdated 1 minute for clock drift).
func (a *AppClient) appJWT() (string, error) {
	now := a.now()
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: a.appID, IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), ExpiresAt: jwt.NewNumericDate(now.Add(9 * time.Minute)),
	})
	return t.SignedString(a.key)
}

// RepoToken returns an installation token that can only push to and open
// pull requests on owner/name, for tenantID. The installation must be bound
// to that tenant: otherwise any tenant could push to someone else's repo.
func (a *AppClient) RepoToken(ctx context.Context, tenantID, owner, name string) (token string, expires time.Time, err error) {
	return a.mintToken(ctx, tenantID, owner, name, map[string]string{"contents": "write", "pull_requests": "write"})
}

// ReadToken is RepoToken that can only read owner/name (contents: read):
// for fetching a mirror, which needs no push (HERO-213).
func (a *AppClient) ReadToken(ctx context.Context, tenantID, owner, name string) (token string, expires time.Time, err error) {
	return a.mintToken(ctx, tenantID, owner, name, map[string]string{"contents": "read"})
}

// PlatformReadToken returns a read-only token for a repo that belongs to
// iamhero itself (such as the skill repos in the i-am-hero-dev org). It
// skips the tenant binding: the files are platform content every tenant
// uses, not the data of one tenant. Never call it with a repo name that
// comes from a user.
func (a *AppClient) PlatformReadToken(ctx context.Context, owner, name string) (token string, expires time.Time, err error) {
	return a.mint(ctx, "", false, owner, name, map[string]string{"contents": "read"})
}

func (a *AppClient) mintToken(ctx context.Context, tenantID, owner, name string, perms map[string]string) (token string, expires time.Time, err error) {
	return a.mint(ctx, tenantID, true, owner, name, perms)
}

// mint asks GitHub for a token limited to one repo; bound says whether the
// installation must be bound to tenantID.
func (a *AppClient) mint(ctx context.Context, tenantID string, bound bool, owner, name string, perms map[string]string) (token string, expires time.Time, err error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) {
		return "", time.Time{}, errx.Validation("bad repo name")
	}
	app, err := a.appJWT()
	if err != nil {
		return "", time.Time{}, err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/installation", "Bearer "+app, nil, &inst)
	if status == http.StatusNotFound {
		return "", time.Time{}, ErrAppNoAccess
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if bound {
		tenants, terr := a.inst.Tenants(ctx, inst.ID)
		if terr != nil {
			return "", time.Time{}, fmt.Errorf("installation tenants: %w", terr)
		}
		if !slices.Contains(tenants, tenantID) {
			return "", time.Time{}, ErrAppNoAccess
		}
	}
	body := map[string]any{
		"repositories": []string{name},
		"permissions":  perms,
	}
	var tok struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	status, err = a.call(ctx, http.MethodPost, "/app/installations/"+strconv.FormatInt(inst.ID, 10)+"/access_tokens", "Bearer "+app, body, &tok)
	if status == http.StatusUnprocessableEntity || status == http.StatusForbidden {
		return "", time.Time{}, fmt.Errorf("%w (it lacks the contents or pull request permission)", ErrAppNoAccess)
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return tok.Token, tok.ExpiresAt, nil
}

// PullRequest is an opened (or found) pull request.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
}

// OpenPR opens head → base on owner/name as the App. If a PR for head is
// already open, it is returned instead (a second run of the same task).
func (a *AppClient) OpenPR(ctx context.Context, token, owner, name, head, base, title, body string) (*PullRequest, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || !reponame.ValidPart(base) {
		return nil, errx.Validation("bad repo or branch name")
	}
	var pr PullRequest
	req := map[string]string{"head": head, "base": base, "title": title, "body": body}
	status, err := a.call(ctx, http.MethodPost, "/repos/"+owner+"/"+name+"/pulls", "token "+token, req, &pr)
	if status == http.StatusUnprocessableEntity {
		var open []PullRequest
		if _, lerr := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/pulls?state=open&head="+url.QueryEscape(owner+":"+head), "token "+token, nil, &open); lerr == nil && len(open) > 0 {
			return &open[0], nil
		}
	}
	if err != nil {
		return nil, err
	}
	return &pr, nil
}

func (a *AppClient) call(ctx context.Context, method, path, auth string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return 0, fmt.Errorf("encode %s: %w", path, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.APIURL+path, body)
	if err != nil {
		return 0, fmt.Errorf("github request %s: %w", path, err)
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("github %s: %w", path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("github %s: read: %w", path, err)
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("github %s %s: %d %s", method, path, resp.StatusCode, bytes.TrimSpace(raw))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return resp.StatusCode, fmt.Errorf("github %s: decode: %w", path, err)
	}
	return resp.StatusCode, nil
}
