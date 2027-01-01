//go:build integration

package storage_test

import (
	"context"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/demo"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/tenant"
	"net/http"
	"testing"
)

func TestStart_CreatesADemoSessionAndRedirectsToToday(t *testing.T) {
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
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
	s := newSite(t, usersFound(t, true), entitlements.NewMemoryRateLimiter(nil))
	r := s.do(t, http.MethodPost, "/demo", nil)
	assert.Equal(t, http.StatusServiceUnavailable, r.code)
	assert.Contains(t, r.body, "not ready")
	if r.cookie != nil { // an anonymous session at most, never the demo tenant
		assert.Equal(t, "tenant= demo=no", s.do(t, http.MethodGet, "/today", r.cookie).body)
	}
}

func TestStart_DoesNotSignARealUserOut(t *testing.T) {
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
	real := s.do(t, http.MethodGet, "/login-as", nil).cookie
	require.NotNil(t, real)

	r := s.do(t, http.MethodPost, "/demo", real)
	assert.Equal(t, http.StatusSeeOther, r.code)
	assert.Equal(t, "/today", r.location)
	assert.Equal(t, "tenant=real-user demo=no", s.do(t, http.MethodGet, "/today", real).body, "still their own account")
}

func TestStart_LimitsSessionsPerAddress(t *testing.T) {
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
	for i := 0; i < demo.StartLimit; i++ {
		require.Equal(t, http.StatusSeeOther, s.do(t, http.MethodPost, "/demo", nil).code, "start %d", i+1)
	}
	r := s.do(t, http.MethodPost, "/demo", nil)
	assert.Equal(t, http.StatusTooManyRequests, r.code)
	assert.Contains(t, r.body, "too many demo sessions")
}

func TestRestrict_DemoSessionGets403OnIdentityRoutesOthersPass(t *testing.T) {
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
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
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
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
	s := newSite(t, usersFound(t, false), entitlements.NewMemoryRateLimiter(nil))
	cookie := s.enter(t)
	r := resetterOn(t, s.ses, nil)
	require.NoError(t, r.Reset(context.Background()))
	assert.EqualValues(t, 1, count(t, s.ses, "user_sessions", demoTenant()))
	assert.Equal(t, "tenant="+demomode.UserID+" demo=yes", s.do(t, http.MethodGet, "/today", cookie).body)
}
