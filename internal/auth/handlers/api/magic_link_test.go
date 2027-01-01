package api_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	authapi "iamhero.dev/internal/auth/handlers/api"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// ----------------------------------------------------------------------------
// MagicLinkRequest tests
// ----------------------------------------------------------------------------

// TestMagicLinkRequest_EmptyEmail verifies that submitting an empty email
// address returns 400 Bad Request without calling the service.
func TestMagicLinkRequest_EmptyEmail(t *testing.T) {
	svc := newMockAuthService(t)
	app := newTestApp(svc, newGithubRegistry())

	body := strings.NewReader("email=")
	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	svc.AssertNotCalled(t, "HandleMagicLinkRequest")
}

// TestMagicLinkRequest_Success verifies that a valid email triggers the service
// and redirects the user to the /magic-link-sent confirmation page.
func TestMagicLinkRequest_Success(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkRequest(mock.Anything, "hero@example.com").Return("tok123", nil)

	app := newTestApp(svc, newGithubRegistry())

	body := strings.NewReader("email=hero%40example.com")
	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther, "expected redirect, got %d", resp.StatusCode)
	assert.Equal(t, "/magic-link-sent", resp.Header.Get("Location"))
}

// TestMagicLinkRequest_ServiceError verifies that a service error (e.g. email
// send failure) results in a 500 Internal Server Error.
func TestMagicLinkRequest_ServiceError(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkRequest(mock.Anything, "hero@example.com").Return("", errors.New("smtp unreachable"))

	app := newTestApp(svc, newGithubRegistry())

	body := strings.NewReader("email=hero%40example.com")
	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// An address that cannot get a mail is the person's mistake: back to the form,
// which says so, not an error page with a 500.
func TestMagicLinkRequest_BadAddressGoesBackToTheForm(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkRequest(mock.Anything, "hero@example").Return("", errx.Validation("invalid email"))
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", strings.NewReader("email=hero%40example"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, "/login?error=email", resp.Header.Get("Location"))
}

// ----------------------------------------------------------------------------
// MagicLinkVerify tests
// ----------------------------------------------------------------------------

// postVerify builds the POST of the confirm form; nonce "" leaves the cookie out.
func postVerify(token, formNonce, cookieNonce string) *http.Request {
	form := url.Values{"token": {token}, "nonce": {formNonce}}
	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link/verify", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookieNonce != "" {
		req.AddCookie(&http.Cookie{Name: "magic_nonce", Value: cookieNonce}) //nolint:gosec // request cookie in a test
	}
	return req
}

func isRedirect(code int) bool { return code == http.StatusFound || code == http.StatusSeeOther }

// TestMagicLinkConfirm_GetDoesNotConsume: opening the link (a mail scanner
// does this too) shows the confirm page and never touches the token.
func TestMagicLinkConfirm_GetDoesNotConsume(t *testing.T) {
	svc := newMockAuthService(t) // no expectations: HandleMagicLinkVerify must not be called
	app := newTestApp(svc, newGithubRegistry())

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token=abc123", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), `name="token" value="abc123"`)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"))
	var nonce *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "magic_nonce" {
			nonce = ck
		}
	}
	require.NotNil(t, nonce)
	assert.True(t, nonce.HttpOnly)
	assert.Contains(t, string(body), nonce.Value, "form carries the same nonce")
}

// TestMagicLinkConfirm_EmptyToken: no token, no page.
func TestMagicLinkConfirm_EmptyToken(t *testing.T) {
	app := newTestApp(newMockAuthService(t), newGithubRegistry())
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.True(t, isRedirect(resp.StatusCode))
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestMagicLinkVerify_Refused: a POST without a token, or whose nonce does not
// match the browser's cookie (cross-site form), never reaches the service.
func TestMagicLinkVerify_Refused(t *testing.T) {
	cases := map[string]*http.Request{
		"empty token":   postVerify("", "n1", "n1"),
		"no cookie":     postVerify("tok", "n1", ""),
		"nonce differs": postVerify("tok", "n1", "n2"),
		"no form nonce": postVerify("tok", "", "n2"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			svc := newMockAuthService(t)
			app := newTestApp(svc, newGithubRegistry())
			resp, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.True(t, isRedirect(resp.StatusCode))
			assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
		})
	}
}

// TestMagicLinkVerify_Success: valid token + matching nonce signs in.
func TestMagicLinkVerify_Success(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkVerify(mock.Anything, "valid-token").
		Return(&model.User{ID: bson.NewObjectID(), Email: "hero@example.com"}, nil)
	app := newTestAppWithSession(svc, newGithubRegistry())

	resp, err := app.Test(postVerify("valid-token", "n1", "n1"), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.True(t, isRedirect(resp.StatusCode))
	assert.Equal(t, "/today", resp.Header.Get("Location"))
}

// TestMagicLinkVerify_ServiceError: an expired or used token fails the sign-in.
func TestMagicLinkVerify_ServiceError(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkVerify(mock.Anything, "expired-token").Return(nil, errors.New("token expired"))
	app := newTestApp(svc, newGithubRegistry())

	resp, err := app.Test(postVerify("expired-token", "n1", "n1"), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestMagicLinkVerify_SessionCreationFails: no session middleware, no sign-in.
func TestMagicLinkVerify_SessionCreationFails(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkVerify(mock.Anything, "valid-token").
		Return(&model.User{ID: bson.NewObjectID(), Email: "hero@example.com"}, nil)
	app := newTestApp(svc, newGithubRegistry())

	resp, err := app.Test(postVerify("valid-token", "n1", "n1"), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, "/login?error=failed", resp.Header.Get("Location"))
}

// TestMagicLinkRequest_RateLimitedLooksSent: a limited request must look like
// a sent mail, so the limit cannot be used to probe addresses.
func TestMagicLinkRequest_RateLimitedLooksSent(t *testing.T) {
	svc := newMockAuthService(t)
	svc.EXPECT().HandleMagicLinkRequest(mock.Anything, "hero@example.com").Return("", auth.ErrRateLimited)
	app := newTestApp(svc, newGithubRegistry())

	req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", strings.NewReader("email=hero@example.com"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, "/magic-link-sent", resp.Header.Get("Location"))
}

func TestMagicLinkRequest_DeliveryUnavailableDoesNotConsultAccounts(t *testing.T) {
	svc := newMockAuthService(t)
	h := authapi.New(svc, newGithubRegistry(), zap.NewNop(), true)
	h.SetMagicLinkDeliveryAvailable(false)
	app := fiber.New()
	app.Post("/auth/magic-link", h.MagicLinkRequest)

	for _, address := range []string{"known@example.com", "unknown@example.com"} {
		req := httptest.NewRequest("POST", "/auth/magic-link", strings.NewReader("email="+address))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.Equal(t, fiber.StatusServiceUnavailable, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, "email sign-in is temporarily unavailable", string(body))
	}
}
