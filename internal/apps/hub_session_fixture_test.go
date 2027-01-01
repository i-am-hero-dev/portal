package apps

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	appmocks "iamhero.dev/internal/apps/mocks"
	runnersvcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// as matches a context of that tenant whose person, and actor, is who.
func as(tid, who string) any {
	return mock.MatchedBy(func(ctx context.Context) bool {
		return tenant.Get(ctx) == tid && actor.Owner(ctx) == who && actor.FromContext(ctx, "").ID == who
	})
}

// signedInApp is an app where every request is tid's, by the person that the header X-Who names.
func signedInApp(tid string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	app.Use(func(c fiber.Ctx) error {
		who := strings.Clone(c.Get("X-Who"))
		ctx := actor.Set(tenant.Set(c.Context(), tid), actor.Actor{ID: who, Type: actor.TypeUser})
		c.SetContext(actor.WithPerson(ctx, who))
		return c.Next()
	})
	return app
}

// call makes a request as who; a form turns it into a form post.
func call(t *testing.T, app *fiber.App, method, path, who, form string) (code int, body string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Who", who)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	assert.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

// sessionMocks are the reads behind the Sessions pages.
type sessionMocks struct {
	events   *appmocks.SessionStore
	projects *appmocks.BriefReader
	holds    *eventmocks.HoldReader
	runners  *appmocks.ActiveRunners
	roles    *eventmocks.SessionRoles
	runs     *eventmocks.HostedRuns
	calls    *eventmocks.HostedCalls
	weeks    *runnersvcmocks.WeekCountStore
}

func newSessionMocks(t *testing.T) *sessionMocks {
	t.Helper()
	return &sessionMocks{
		events: appmocks.NewSessionStore(t), projects: appmocks.NewBriefReader(t), holds: eventmocks.NewHoldReader(t),
		runners: appmocks.NewActiveRunners(t), roles: eventmocks.NewSessionRoles(t), runs: eventmocks.NewHostedRuns(t),
		calls: eventmocks.NewHostedCalls(t), weeks: runnersvcmocks.NewWeekCountStore(t),
	}
}

// deps wires the Sessions list and board over the mocks, as the hub wires them over MongoDB.
func (m *sessionMocks) deps() *sessionDeps {
	return assembleSessions(&sessionSources{
		events: m.events, projects: m.projects, holds: m.holds, runners: m.runners,
		roles: m.roles, runs: m.runs, calls: m.calls, weeks: m.weeks,
	}, zap.NewNop())
}

// quiet answers, to that context only, the reads that find nothing in these tests.
func (m *sessionMocks) quiet(ctx any) {
	m.runners.EXPECT().FindActive(ctx).Return(nil, nil).Maybe()
	m.roles.EXPECT().SessionRoles(ctx).Return(nil, nil).Maybe()
	m.runs.EXPECT().RecentHosted(ctx, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.weeks.EXPECT().WeeksSince(ctx, mock.Anything).Return(nil, nil).Maybe()
	m.events.EXPECT().ListRoutes(ctx).Return(nil, nil).Maybe()
}
