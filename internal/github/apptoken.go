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
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/outcall"
	"iamhero.dev/pkg/reponame"
)

// ErrAppNoAccess: the App is not installed on the repo, or the
// installation is not bound to this tenant (HERO-116), or it lacks the
// permissions. The text goes to the "needs PR" flag (HERO-170).
var ErrAppNoAccess = errx.Forbidden("the iamhero GitHub App has no access to this repo")

// errAppPermission: the App is on the repo, and GitHub gives it no token for what was
// asked. It is an ErrAppNoAccess too.
var errAppPermission = fmt.Errorf("%w (it lacks the contents or pull request permission)", ErrAppNoAccess)

// Installations says whether an installation may be used (ghinstall.Service).
type Installations interface {
	MayUse(ctx context.Context, installationID int64, repo string, use *ghinstall.Use) error
}

// AppClient acts as the GitHub App itself (JWT signed with its private
// key): it mints repo-scoped installation tokens and opens pull requests.
// Used for branch delivery of agent runs (HERO-170); the token reaches the
// runner on the owner's machine and lives one hour.
type AppClient struct {
	appID      string
	key        *rsa.PrivateKey
	inst       Installations
	APIURL     string // https://api.github.com; tests use httptest
	http       *http.Client
	now        func() time.Time
	tokenCache *installationTokenCache
}

// SetTransport sends the calls to GitHub through rt; tests lose answers with it.
func (a *AppClient) SetTransport(rt http.RoundTripper) {
	a.http.Transport = &outcall.Transport{Target: "github", Base: rt}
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
	return &AppClient{appID: appID, key: key, inst: inst, APIURL: "https://api.github.com", http: &http.Client{Timeout: 15 * time.Second, Transport: &outcall.Transport{Target: "github"}}, now: time.Now}, nil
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
// pull requests on owner/name, for use. The installation must be bound to its
// tenant, and be the person's own or allowed in the project: otherwise anybody
// could push to someone else's repo.
func (a *AppClient) RepoToken(ctx context.Context, use *ghinstall.Use, owner, name string) (token string, expires time.Time, err error) {
	return a.mintToken(ctx, use, owner, name, repoPermissions(true))
}

// ReadToken is RepoToken that can only read owner/name (contents: read):
// for fetching a mirror, which needs no push (HERO-213).
func (a *AppClient) ReadToken(ctx context.Context, use *ghinstall.Use, owner, name string) (token string, expires time.Time, err error) {
	return a.mintToken(ctx, use, owner, name, repoPermissions(false))
}

// PlatformReadToken returns a read-only token for a repo that belongs to
// iamhero itself (such as the skill repos in the i-am-hero-dev org). It
// skips the tenant binding: the files are platform content every tenant
// uses, not the data of one tenant. Never call it with a repo name that
// comes from a user.
func (a *AppClient) PlatformReadToken(ctx context.Context, owner, name string) (token string, expires time.Time, err error) {
	return a.mint(ctx, nil, owner, name, map[string]string{"contents": "read"})
}

func (a *AppClient) mintToken(ctx context.Context, use *ghinstall.Use, owner, name string, perms map[string]string) (token string, expires time.Time, err error) {
	return a.mint(ctx, use, owner, name, perms)
}

// mintUncached asks GitHub for a token limited to one repository.
func (a *AppClient) mintUncached(ctx context.Context, use *ghinstall.Use, owner, name string, perms map[string]string) (installationToken, error) {
	app, err := a.appJWT()
	if err != nil {
		return installationToken{}, err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+name+"/installation", "Bearer "+app, nil, &inst)
	if status == http.StatusNotFound {
		return installationToken{}, ErrAppNoAccess
	}
	if err != nil {
		return installationToken{}, err
	}
	if authErr := a.checkInstallation(ctx, use, owner, name, inst.ID); authErr != nil {
		return installationToken{}, authErr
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
	var limited *RateLimitError
	if !errors.As(err, &limited) && (status == http.StatusUnprocessableEntity || status == http.StatusForbidden) {
		return installationToken{}, errAppPermission
	}
	if err != nil {
		return installationToken{}, err
	}
	return installationToken{Installation: inst.ID, Token: tok.Token, ExpiresAt: tok.ExpiresAt}, nil
}

// checkInstallation refuses a use the connection's owner did not agree to; a
// nil use is platform content (PlatformReadToken) and needs no agreement.
func (a *AppClient) checkInstallation(ctx context.Context, use *ghinstall.Use, owner, name string, installation int64) error {
	if use == nil {
		return nil
	}
	err := a.inst.MayUse(ctx, installation, owner+"/"+name, use)
	switch {
	case errors.Is(err, ghinstall.ErrNotBound):
		return ErrAppNoAccess
	case errors.Is(err, ghinstall.ErrNotLent):
		return err
	case err != nil:
		return fmt.Errorf("installation binding: %w", err)
	}
	return nil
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
	return a.callUpTo(ctx, 1<<20, method, path, auth, in, out)
}

// errTooBig: the answer is longer than the caller reads. Asking again gives the same.
var errTooBig = errors.New("the answer is too big")

// callUpTo is call for an answer that may be bigger than 1 MiB.
func (a *AppClient) callUpTo(ctx context.Context, limit int64, method, path, auth string, in, out any) (int, error) {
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("github %s: read: %w", path, err)
	}
	if int64(len(raw)) > limit && resp.StatusCode < 300 && out != nil {
		return resp.StatusCode, fmt.Errorf("github %s: %w (%d bytes)", path, errTooBig, limit)
	}
	if limited := rateLimited(method, path, resp, raw, a.now()); limited != nil {
		return resp.StatusCode, limited
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("github %s %s: %d %s", method, path, resp.StatusCode, bytes.TrimSpace(raw))
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return resp.StatusCode, fmt.Errorf("github %s: decode: %w", path, err)
	}
	return resp.StatusCode, nil
}
