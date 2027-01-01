package usersession_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/dockertool"
)

func TestBegin_WritesRecordAndSessionWorks(t *testing.T) {
	e := newEnv(t)
	cookie, row := e.login(t, "")
	e.finds(row).Once()

	require.Equal(t, "u1", row.TenantID)
	require.Equal(t, "Chrome on Windows", row.Label)
	require.Equal(t, "device", row.Method)
	require.Equal(t, e.now.Add(usersession.DefaultLifetime), row.ExpiresAt)
	require.NotContains(t, cookie.Value, row.ID, "the record handle is not the cookie value")

	code, body, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "all", body)
}

func TestBegin_SessionIDChangesAtSignIn(t *testing.T) {
	e := newEnv(t)
	planted, row := e.login(t, "") // some earlier session id
	e.finds(row).Once()
	e.store.EXPECT().Create(mock.Anything, mock.Anything).Return(nil).Once()
	req := httptest.NewRequest(http.MethodGet, "/login-as", nil)
	req.AddCookie(planted)
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	var fresh string
	for _, c := range resp.Cookies() {
		if c.Name == "session_id" {
			fresh = c.Value
		}
	}
	require.NotEmpty(t, fresh)
	require.NotEqual(t, planted.Value, fresh, "signing in regenerates the id (no session fixation)")
	require.NoError(t, resp.Body.Close())
}

func TestGuard_RevokeEndsTheSessionOnTheNextRequest(t *testing.T) {
	e := newEnv(t)
	cookie, row := e.login(t, "")
	e.finds(row).Twice() // the first request and the revoke
	code, _, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)

	e.store.EXPECT().Delete(inTenant("u1"), row.ID).Return(nil).Once()
	e.store.EXPECT().FindByID(mock.Anything, row.ID).Return(nil, usersession.ErrNotFound).Once()
	require.NoError(t, e.svc.Revoke(tenantCtx("u1"), "u1", row.ID))

	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code, "revoked: next request is signed out")
	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code, "and stays signed out")
}

func TestRevoke_OtherUsersSessionIsNotFound(t *testing.T) {
	e := newEnv(t)
	_, row := e.login(t, "")
	e.finds(row).Once()
	// No Delete is expected: the record of another user stays untouched.
	require.Error(t, e.svc.Revoke(tenantCtx("u2"), "u2", row.ID))
}

func TestGuard_ExpiredSessionIsRejected(t *testing.T) {
	e := newEnv(t)
	cookie, row := e.login(t, "?hours=2")
	e.finds(row).Twice()
	code, _, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)

	e.now = e.now.Add(3 * time.Hour) // the TTL index has not run yet; the guard does not wait for it
	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code)
}

func TestGuard_AreaLimitedSessionGetsTheTokenStyleScope(t *testing.T) {
	e := newEnv(t)
	cookie, row := e.login(t, "?areas=Work")
	e.finds(row).Once()
	e.projects.EXPECT().ProjectIDsInAreas(mock.Anything, []string{"Work"}).Return([]bson.ObjectID{e.work}, nil).Once()
	code, body, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "Work|"+e.work.Hex(), body, "same Scope{Areas, ProjectIDs} an area-limited API token gets")
}

func TestGuard_AreaLimitedSessionCannotMintCredentials(t *testing.T) {
	e := newEnv(t)
	limited, row := e.login(t, "?areas=Work")
	e.finds(row)
	// Approving a pairing mints a tenant-wide runner token; a tenant is shared as a whole.
	for _, path := range []string{"/settings/tokens", "/settings/runners", "/settings/tenants", "/invite"} {
		code, _, _ := e.get(t, path, limited)
		require.Equal(t, http.StatusForbidden, code, path)
	}

	full, fullRow := e.login(t, "")
	e.finds(fullRow).Once()
	code, _, _ := e.get(t, "/settings/tokens", full)
	require.Equal(t, http.StatusOK, code, "an unlimited session is not affected")
}

// The Access page itself is open to an area-limited sign-in (it shows its own
// browser); the pages that mint computer tokens stay blocked.
func TestGuard_AreaLimitedSessionOpensAccessButNotConnect(t *testing.T) {
	e := newEnv(t)
	limited, row := e.login(t, "?areas=Work")
	e.finds(row).Twice()
	e.projects.EXPECT().ProjectIDsInAreas(mock.Anything, []string{"Work"}).Return([]bson.ObjectID{e.work}, nil).Once()
	code, _, _ := e.get(t, "/settings/access", limited)
	require.Equal(t, http.StatusOK, code)
	code, _, _ = e.get(t, "/settings/hook-login", limited)
	require.Equal(t, http.StatusForbidden, code)
}

func TestGuard_SessionWithoutRecordStillWorks(t *testing.T) {
	e := newEnv(t)
	e.app.Get("/legacy-login", func(c fiber.Ctx) error {
		session.FromContext(c).Set(authmw.SessionKeyUserID, "u9") // created before records existed
		return c.SendString("ok")
	})
	_, _, cookies := e.get(t, "/legacy-login")
	var sid *http.Cookie
	for _, c := range cookies {
		if c.Name == "session_id" {
			sid = c
		}
	}
	require.NotNil(t, sid)
	code, _, _ := e.get(t, "/whoami", sid)
	require.Equal(t, http.StatusOK, code)
}
