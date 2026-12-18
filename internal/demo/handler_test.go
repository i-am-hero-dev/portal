package demo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	fiberredis "github.com/gofiber/storage/redis/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	authmw "iamhero.dev/internal/auth/middleware"
	authmodel "iamhero.dev/internal/auth/model"
	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/usersession"
	sessionstore "iamhero.dev/internal/usersession/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type fakeUsers struct{ missing bool }

func (f fakeUsers) GetCurrentUser(_ context.Context, id string) (*authmodel.User, error) {
	if f.missing {
		return nil, errors.New("not found")
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	return &authmodel.User{ID: oid, Email: demomode.Email, DisplayName: demomode.DisplayName}, nil
}

type noProjects struct{}

func (noProjects) ProjectIDsInAreas(context.Context, []string) ([]bson.ObjectID, error) {
	return nil, nil
}

// site is the hub's real middleware order in front of three stand-in pages:
// the session on Redis, the tenant, the guard, the demo restriction and the
// per-user rate limiter with the visitor key.
type site struct {
	app      *fiber.App
	sessions *usersession.Service
}

func newSite(t *testing.T, users Users, startLimiter entitlements.RateLimiter) *site {
	t.Helper()
	ses := testSession(t)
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
		Plans: planByTenant{demo: billingmodel.PlanDemo, other: plan}, Counters: entitlements.NewMemoryCounters(), Logger: log,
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
	app.Use(authmw.TenantInjection(nil, zap.NewNop()))
	app.Use(usersession.Guard(sessions, noProjects{}, rdb, log))
	app.Use(Restrict())
	app.Use(entitlements.RateLimit(ents, entitlements.NewMemoryRateLimiter(nil), log, entitlements.WithVisitorKey(VisitorKey)))
	NewHandler(sessions, users, startLimiter, log).RegisterRoutes(app)
	app.Get("/login-as", func(c fiber.Ctx) error { // a real user, for contrast
		return sessions.Begin(c, usersession.BeginInput{UserID: "real-user", Method: "google"})
	})
	app.Get("/today", func(c fiber.Ctx) error {
		return c.SendString("tenant=" + tenant.Get(c.Context()) + " demo=" + map[bool]string{true: "yes", false: "no"}[demomode.Active(c.Context())])
	})
	app.Get("/settings/tokens", func(c fiber.Ctx) error { return c.SendString("tokens page") })
	app.Post("/api/v1/tasks", func(c fiber.Ctx) error { return c.SendString("created") })
	return &site{app: app, sessions: sessions}
}

// planByTenant puts the demo tenant on the demo plan and everybody else on
// another one, like billing.PlanOf does.
type planByTenant struct{ demo, other billingmodel.Plan }

func (p planByTenant) PlanOf(_ context.Context, tenantID string) (billingmodel.Plan, error) {
	if tenantID == demomode.UserID {
		return p.demo, nil
	}
	return p.other, nil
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
	resp, err := s.app.Test(req)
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

func TestStart_CreatesADemoSessionAndRedirectsToToday(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	r := s.do(t, http.MethodPost, "/demo", nil)
	assert.Equal(t, http.StatusSeeOther, r.code)
	assert.Equal(t, "/today", r.location)
	require.NotNil(t, r.cookie)

	today := s.do(t, http.MethodGet, "/today", r.cookie)
	assert.Equal(t, 200, today.code)
	assert.Equal(t, "tenant="+demomode.UserID+" demo=yes", today.body, "a normal tenant session of the demo user, marked demo")

	recs, err := s.sessions.List(tenant.Set(context.Background(), demomode.UserID))
	require.NoError(t, err)
	require.Len(t, recs, 1)
	assert.Equal(t, demomode.Method, recs[0].Method)
	assert.WithinDuration(t, recs[0].CreatedAt.Add(demomode.SessionLifetime), recs[0].ExpiresAt, 1e9)
}

func TestStart_DemoIsNotReadyUntilTheSeedRan(t *testing.T) {
	s := newSite(t, fakeUsers{missing: true}, entitlements.NewMemoryRateLimiter(nil))
	r := s.do(t, http.MethodPost, "/demo", nil)
	assert.Equal(t, http.StatusServiceUnavailable, r.code)
	assert.Contains(t, r.body, "not ready")
	if r.cookie != nil { // an anonymous session at most, never the demo tenant
		assert.Equal(t, "tenant= demo=no", s.do(t, http.MethodGet, "/today", r.cookie).body)
	}
}

func TestStart_DoesNotSignARealUserOut(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	real := s.do(t, http.MethodGet, "/login-as", nil).cookie
	require.NotNil(t, real)

	r := s.do(t, http.MethodPost, "/demo", real)
	assert.Equal(t, http.StatusSeeOther, r.code)
	assert.Equal(t, "/today", r.location)
	assert.Equal(t, "tenant=real-user demo=no", s.do(t, http.MethodGet, "/today", real).body, "still their own account")
}

func TestStart_LimitsSessionsPerAddress(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	for i := 0; i < startLimit; i++ {
		require.Equal(t, http.StatusSeeOther, s.do(t, http.MethodPost, "/demo", nil).code, "start %d", i+1)
	}
	r := s.do(t, http.MethodPost, "/demo", nil)
	assert.Equal(t, http.StatusTooManyRequests, r.code)
	assert.Contains(t, r.body, "too many demo sessions")
}

func TestRestrict_DemoSessionGets403OnIdentityRoutesOthersPass(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	demoCookie := s.enter(t)

	r := s.do(t, http.MethodGet, "/settings/tokens", demoCookie)
	assert.Equal(t, http.StatusForbidden, r.code)
	assert.Contains(t, r.body, "not available in the shared demo", "an answer a person can act on")
	assert.Equal(t, http.StatusForbidden, s.do(t, http.MethodGet, "/Settings/Tokens/", demoCookie).code, "case and slash do not get around it")
	assert.Equal(t, "created", s.do(t, http.MethodPost, "/api/v1/tasks", demoCookie).body, "ordinary work is allowed")

	realCookie := s.do(t, http.MethodGet, "/login-as", nil).cookie
	assert.Equal(t, "tokens page", s.do(t, http.MethodGet, "/settings/tokens", realCookie).body, "a real account is not restricted")
	assert.Equal(t, "tokens page", s.do(t, http.MethodGet, "/settings/tokens", nil).body[:11], "no session: the guard and RequireAuth decide, not Restrict")
}

// TestRateLimit_EachVisitorHasTheirOwnBudget: two visitors share the demo
// user, but a visitor who used up the plan's web budget does not lock the
// other one out.
func TestRateLimit_EachVisitorHasTheirOwnBudget(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	a, b := s.enter(t), s.enter(t)
	web := billingmodel.PlanDemo.Entitlements().WebRPM
	for i := 0; i < web; i++ {
		require.Equal(t, 200, s.do(t, http.MethodGet, "/today", a).code, "request %d", i+1)
	}
	assert.Equal(t, http.StatusTooManyRequests, s.do(t, http.MethodGet, "/today", a).code, "visitor a is over the demo plan's limit")
	assert.Equal(t, 200, s.do(t, http.MethodGet, "/today", b).code, "visitor b still has a full budget")
}

// TestSessionSurvivesAReset: the visitor in the middle of a click keeps their
// session when the hourly reset rebuilds the data.
func TestSessionSurvivesAReset(t *testing.T) {
	s := newSite(t, fakeUsers{}, entitlements.NewMemoryRateLimiter(nil))
	cookie := s.enter(t)
	r, ses := newResetter(t, nil) // same database as the site: the test name decides it
	require.NoError(t, r.Reset(context.Background()))
	assert.EqualValues(t, 1, count(t, ses, "user_sessions", demoTenant()))
	assert.Equal(t, "tenant="+demomode.UserID+" demo=yes", s.do(t, http.MethodGet, "/today", cookie).body)
}
