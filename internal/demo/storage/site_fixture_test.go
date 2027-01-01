//go:build integration

package storage_test

import (
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	fiberredis "github.com/gofiber/storage/redis/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"iamhero.dev/internal/audit"
	authmw "iamhero.dev/internal/auth/middleware"
	authmodel "iamhero.dev/internal/auth/model"
	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/demo"
	demomocks "iamhero.dev/internal/demo/mocks"
	"iamhero.dev/internal/entitlements"
	entmocks "iamhero.dev/internal/entitlements/mocks"
	"iamhero.dev/internal/usersession"
	sessionmocks "iamhero.dev/internal/usersession/mocks"
	sessionstore "iamhero.dev/internal/usersession/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// usersFound answers the seeded demo user, or none when the seed has not run.
func usersFound(t *testing.T, missing bool) demo.Users {
	t.Helper()
	m := demomocks.NewUsers(t)
	m.EXPECT().GetCurrentUser(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string) (*authmodel.User, error) {
			if missing {
				return nil, errors.New("not found")
			}
			oid, err := bson.ObjectIDFromHex(id)
			if err != nil {
				return nil, err
			}
			return &authmodel.User{ID: oid, Email: demomode.Email, DisplayName: demomode.DisplayName}, nil
		}).Maybe()
	return m
}

// plansByTenant puts the demo tenant on the demo plan and everybody else on
// another one, like billing.PlanOf does.
func plansByTenant(t *testing.T, demoPlan, other billingmodel.Plan) entitlements.PlanSource {
	t.Helper()
	m := entmocks.NewPlanSource(t)
	m.EXPECT().PlanOf(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tenantID string) (billingmodel.Plan, error) {
			if tenantID == demomode.UserID {
				return demoPlan, nil
			}
			return other, nil
		}).Maybe()
	m.EXPECT().Payer(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tenantID string) (string, []string, error) {
			return tenantID, []string{tenantID}, nil
		}).Maybe()
	return m
}

// noProjects finds no project in any area.
func noProjects(t *testing.T) usersession.ProjectResolver {
	t.Helper()
	m := sessionmocks.NewProjectResolver(t)
	m.EXPECT().ProjectIDsInAreas(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return m
}

// site is the hub's real middleware order in front of three stand-in pages:
// the session on Redis, the tenant, the guard, the demo restriction and the
// per-user rate limiter with the visitor key.
type site struct {
	app      *fiber.App
	sessions *usersession.Service
	ses      *mg.Session
}

// newSite is the public demo: one account.
func newSite(t *testing.T, users demo.Users, startLimiter entitlements.RateLimiter) *site {
	t.Helper()
	return siteOn(t, testSession(t), users, startLimiter, nil)
}

// siteOn is the site over ses; with qa it is a throwaway app with both accounts.
func siteOn(t *testing.T, ses *mg.Session, users demo.Users, startLimiter entitlements.RateLimiter, qa demo.Tenants) *site {
	t.Helper()
	log := zap.NewNop()
	store := sessionstore.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	sessions := usersession.New(store, audit.NewNoOpService(), log)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	sessionHandler, _ := session.NewWithStore(session.Config{Storage: fiberredis.New(fiberredis.Config{URL: "redis://" + mr.Addr()})})

	plan := billingmodel.PlanOwner // the sign-in as a real user must not hit the demo caps
	ents, err := entitlements.New(entitlements.Config{
		Plans: plansByTenant(t, billingmodel.PlanDemo, plan), Counters: entitlements.NewMemoryCounters(), Logger: log,
	})
	require.NoError(t, err)

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var fe *fiber.Error
		switch {
		case errors.As(err, &fe):
			return c.Status(fe.Code).SendString(fe.Message)
		case errx.IsDomainError(err):
			return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
		}
		return c.Status(http.StatusInternalServerError).SendString(err.Error())
	}})
	app.Use(sessionHandler)
	app.Use(authmw.TenantInjection(qa, zap.NewNop()))
	app.Use(usersession.Guard(sessions, noProjects(t), rdb, log))
	app.Use(demo.Restrict())
	app.Use(entitlements.RateLimit(ents, entitlements.NewMemoryRateLimiter(nil), log, entitlements.WithVisitorKey(demo.VisitorKey)))
	h := demo.NewHandler(sessions, users, startLimiter, log)
	if qa != nil {
		h.EnableQA(qa, builtAt)
	}
	h.RegisterRoutes(app)
	app.Get("/login-as", func(c fiber.Ctx) error { // a real user, for contrast
		return sessions.Begin(c, usersession.BeginInput{UserID: "real-user", Method: "google"})
	})
	app.Get("/today", func(c fiber.Ctx) error {
		return c.SendString("tenant=" + tenant.Get(c.Context()) + " demo=" + map[bool]string{true: "yes", false: "no"}[demomode.Active(c.Context())])
	})
	app.Get("/settings/tokens", func(c fiber.Ctx) error { return c.SendString("tokens page") })
	app.Post("/api/v1/tasks", func(c fiber.Ctx) error { return c.SendString("created") })
	return &site{app: app, sessions: sessions, ses: ses}
}

type reply struct {
	code     int
	body     string
	location string
	cookie   *http.Cookie
}

func (s *site) do(t *testing.T, method, path string, cookie *http.Cookie) reply {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	req.Header.Set("Accept", "text/plain")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := s.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	out := reply{code: resp.StatusCode, body: string(raw), location: resp.Header.Get("Location")}
	for _, ck := range resp.Cookies() {
		if ck.Name == "session_id" {
			out.cookie = ck
		}
	}
	return out
}

// enter does what the button does and returns the demo visitor's cookie.
func (s *site) enter(t *testing.T) *http.Cookie {
	t.Helper()
	r := s.do(t, http.MethodPost, "/demo", nil)
	require.Equal(t, http.StatusSeeOther, r.code, r.body)
	require.NotNil(t, r.cookie)
	return r.cookie
}
