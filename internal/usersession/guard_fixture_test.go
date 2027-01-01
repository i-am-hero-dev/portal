package usersession_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/internal/usersession/mocks"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type env struct {
	app      *fiber.App
	svc      *usersession.Service
	store    *mocks.Storage
	projects *mocks.ProjectResolver
	work     bson.ObjectID
	now      time.Time
}

// noRedis is a client that never connects: the guard then skips the "last seen" write.
func noRedis(t *testing.T) *redis.Client {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{MaxRetries: -1, DialerRetries: 1, Dialer: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no redis in this test")
	}})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	return rdb
}

// newEnv builds the app in the hub's order: session, tenant injection,
// guard. /login-as?... signs in through Begin like the real handlers do.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{store: mocks.NewStorage(t), projects: mocks.NewProjectResolver(t), work: bson.NewObjectID(), now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	e.svc = usersession.New(e.store, audit.NewNoOpService(), zap.NewNop())
	e.svc.SetNow(func() time.Time { return e.now })

	e.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sessionHandler, _ := session.NewWithStore()
	e.app.Use(sessionHandler)
	e.app.Use(authmw.TenantInjection(nil, zap.NewNop()))
	e.app.Use(usersession.Guard(e.svc, e.projects, noRedis(t), zap.NewNop()))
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
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw), resp.Cookies()
}

// login signs in and returns the cookie with the record that was stored for it.
func (e *env) login(t *testing.T, query string) (*http.Cookie, *usersession.Session) {
	t.Helper()
	var row *usersession.Session
	e.store.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, s *usersession.Session) { row = s }).Return(nil).Once()
	code, _, cookies := e.get(t, "/login-as"+query)
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, row)
	for _, c := range cookies {
		if c.Name == "session_id" && c.Value != "" {
			return c, row
		}
	}
	require.FailNow(t, "no session cookie issued")
	return nil, nil
}

// finds lets the guard or a service read the record.
func (e *env) finds(row *usersession.Session) *mocks.Storage_FindByID_Call {
	return e.store.EXPECT().FindByID(mock.Anything, row.ID).Return(row, nil)
}

func tenantCtx(id string) context.Context { return tenant.Set(context.Background(), id) }

func inTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}
