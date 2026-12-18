package usersession_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type projects struct{ work bson.ObjectID }

func (p projects) ProjectIDsInAreas(_ context.Context, areas []string) ([]bson.ObjectID, error) {
	if len(areas) == 1 && areas[0] == "Work" {
		return []bson.ObjectID{p.work}, nil
	}
	return nil, nil
}

type env struct {
	app   *fiber.App
	svc   *usersession.Service
	store *memStore
	work  bson.ObjectID
	now   time.Time
}

// newEnv builds the app in the hub's order: session, tenant injection,
// guard. /login-as?... signs in through Begin like the real handlers do.
func newEnv(t *testing.T) *env {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	e := &env{store: newMemStore(), work: bson.NewObjectID(), now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	e.svc = usersession.New(e.store, audit.NewNoOpService(), zap.NewNop())
	e.svc.SetNow(func() time.Time { return e.now })

	e.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sessionHandler, _ := session.NewWithStore()
	e.app.Use(sessionHandler)
	e.app.Use(authmw.TenantInjection(nil, zap.NewNop()))
	e.app.Use(usersession.Guard(e.svc, projects{work: e.work}, rdb, zap.NewNop()))
	e.app.Get("/login-as", func(c fiber.Ctx) error {
		in := usersession.BeginInput{UserID: "u1", Email: "o@example.com", Method: "device"}
		if a := c.Query("areas"); a != "" {
			in.Areas = strings.Split(a, ",")
		}
		if d := c.Query("hours"); d != "" {
			dur, err := time.ParseDuration(d + "h")
			if err != nil {
				return err
			}
			in.Lifetime = dur
		}
		return e.svc.Begin(c, in)
	})
	e.app.Get("/whoami", func(c fiber.Ctx) error {
		if tenant.Get(c.Context()) == "" {
			return errx.Unauthorized("sign in")
		}
		out := "all"
		if s := areascope.From(c.Context()); s != nil {
			ids := make([]string, 0, len(s.ProjectIDs))
			for _, id := range s.ProjectIDs {
				ids = append(ids, id.Hex())
			}
			out = strings.Join(s.Areas, ",") + "|" + strings.Join(ids, ",")
		}
		return c.SendString(out)
	})
	e.app.Get("/settings/tokens", func(c fiber.Ctx) error { return c.SendString("tokens page") })
	e.app.Get("/settings/runners", func(c fiber.Ctx) error { return c.SendString("runners page") })
	e.app.Get("/settings/access", func(c fiber.Ctx) error { return c.SendString("access page") })
	e.app.Get("/settings/hook-login", func(c fiber.Ctx) error { return c.SendString("connect page") })
	return e
}

func (e *env) get(t *testing.T, path string, send ...*http.Cookie) (code int, body string, set []*http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/120.0 Safari/537.36")
	for _, c := range send {
		req.AddCookie(c)
	}
	resp, err := e.app.Test(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw), resp.Cookies()
}

func (e *env) login(t *testing.T, query string) *http.Cookie {
	t.Helper()
	code, _, cookies := e.get(t, "/login-as"+query)
	require.Equal(t, http.StatusOK, code)
	for _, c := range cookies {
		if c.Name == "session_id" && c.Value != "" {
			return c
		}
	}
	require.FailNow(t, "no session cookie issued")
	return nil
}

func (e *env) onlyRow(t *testing.T) *usersession.Session {
	t.Helper()
	require.Len(t, e.store.rows, 1)
	for _, r := range e.store.rows {
		return r
	}
	return nil
}

func TestBegin_WritesRecordAndSessionWorks(t *testing.T) {
	e := newEnv(t)
	cookie := e.login(t, "")

	row := e.onlyRow(t)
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
	planted := e.login(t, "") // some earlier session id
	req := httptest.NewRequest(http.MethodGet, "/login-as", nil)
	req.AddCookie(planted)
	resp, err := e.app.Test(req)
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
	cookie := e.login(t, "")
	row := e.onlyRow(t)
	code, _, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)

	require.NoError(t, e.svc.Revoke(tenantCtx("u1"), "u1", row.ID))

	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code, "revoked: next request is signed out")
	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code, "and stays signed out")
}

func TestRevoke_OtherUsersSessionIsNotFound(t *testing.T) {
	e := newEnv(t)
	e.login(t, "")
	row := e.onlyRow(t)
	require.Error(t, e.svc.Revoke(tenantCtx("u2"), "u2", row.ID))
	require.Len(t, e.store.rows, 1, "untouched")
}

func TestGuard_ExpiredSessionIsRejected(t *testing.T) {
	e := newEnv(t)
	cookie := e.login(t, "?hours=2")
	code, _, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)

	e.now = e.now.Add(3 * time.Hour) // the TTL index has not run yet; the guard does not wait for it
	code, _, _ = e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusUnauthorized, code)
}

func TestGuard_AreaLimitedSessionGetsTheTokenStyleScope(t *testing.T) {
	e := newEnv(t)
	cookie := e.login(t, "?areas=Work")
	code, body, _ := e.get(t, "/whoami", cookie)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "Work|"+e.work.Hex(), body, "same Scope{Areas, ProjectIDs} an area-limited API token gets")
}

func TestGuard_AreaLimitedSessionCannotMintCredentials(t *testing.T) {
	e := newEnv(t)
	limited := e.login(t, "?areas=Work")
	code, _, _ := e.get(t, "/settings/tokens", limited)
	require.Equal(t, http.StatusForbidden, code)
	code, _, _ = e.get(t, "/settings/runners", limited)
	require.Equal(t, http.StatusForbidden, code, "approving a pairing mints a tenant-wide runner token")

	full := e.login(t, "")
	code, _, _ = e.get(t, "/settings/tokens", full)
	require.Equal(t, http.StatusOK, code, "an unlimited session is not affected")
}

// The Access page itself is open to an area-limited sign-in (it shows its own
// browser); the pages that mint computer tokens stay blocked.
func TestGuard_AreaLimitedSessionOpensAccessButNotConnect(t *testing.T) {
	e := newEnv(t)
	limited := e.login(t, "?areas=Work")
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
