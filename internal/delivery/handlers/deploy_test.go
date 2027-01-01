package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/dockertool"
)

type fakeDeployer struct{}

func (fakeDeployer) Deploy(context.Context, delivery.Deploy) (*delivery.DeployResult, error) {
	return &delivery.DeployResult{Tasks: []string{}}, nil
}

func (fakeDeployer) Rollback(context.Context, delivery.Rollback) (*delivery.DeployResult, error) {
	return &delivery.DeployResult{Tasks: []string{}, RolledBack: []string{"DEMO-1"}}, nil
}

type released []string

func (r *released) RolledBack(_ context.Context, in *release.Rollback) (projects, held int, err error) {
	*r = append(*r, in.ID+": "+in.Repo+" back to "+in.SHA+" without "+strings.Join(in.Off, " "))
	return len(*r), 0, nil
}

func (r *released) Deployed(_ context.Context, repo, sha string) (int, error) {
	*r = append(*r, repo+" "+sha)
	return len(*r), nil
}

// Only a production marker that names its repo says what is on production.
func TestDeploy_ProductionIsHandedToReleases(t *testing.T) {
	for body, want := range map[string]released{
		`{"env":"production","repo":"acme/app","sha":"a1"}`:  {"acme/app a1"},
		`{"env":"Production ","repo":"acme/app","sha":"a1"}`: {"acme/app a1"},
		`{"env":"staging","repo":"acme/app","sha":"a1"}`:     nil,
		`{"env":"production","sha":"a1"}`:                    nil,
	} {
		var got released
		app := fiber.New()
		New(fakeDeployer{}).WithReleases(&got).RegisterRoutes(app)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		answer, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, want != nil, strings.Contains(string(answer), `"release_projects":1`), string(answer))
		assert.Contains(t, string(answer), `"tasks":[]`)
		assert.Equal(t, http.StatusOK, resp.StatusCode, body)
		assert.Equal(t, want, got, body)
	}
}

// A computer's token marks the tasks, but does not say what is on production.
func TestDeploy_NeedsTheReleaseScope(t *testing.T) {
	for scope, want := range map[string]released{
		tokenmodel.ScopeTasksWrite:    nil,
		tokenmodel.ScopeReleasesWrite: {"acme/app a1"},
	} {
		var got released
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(tokenhandlers.WithToken(c.Context(), &tokenmodel.Token{Scopes: []string{scope}}))
			return c.Next()
		})
		New(fakeDeployer{}).WithReleases(&got).RegisterRoutes(app)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(`{"env":"production","repo":"acme/app","sha":"a1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		answer, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Contains(t, string(answer), `"tasks":[]`, "the tasks are marked either way")
		assert.Equal(t, want == nil, strings.Contains(string(answer), `"release_refused"`), string(answer))
		assert.Equal(t, want, got, scope)
	}
}

// A project that has the repo and did not take the commit is in the answer; a
// marker that is not about production asks for none.
func TestDeploy_SaysWhichProjectsWereSkipped(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"env":"production","repo":"acme/app","sha":"a1"}`, `"release_skipped":["DEMO: acme/app"]`},
		{`{"env":"production","repo":"acme/app","sha":"a1","rolled_back":["b2"]}`, `"release_skipped":["DEMO: acme/app"]`},
		{`{"env":"staging","repo":"acme/app","sha":"a1"}`, ""},
	} {
		var got released
		app := fiber.New()
		New(fakeDeployer{}).WithReleases(&got).WithSkipped(func(_ context.Context, repo string) []string {
			return []string{"DEMO: " + repo}
		}).RegisterRoutes(app)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		answer, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		if tc.want == "" {
			assert.NotContains(t, string(answer), "release_skipped")
			continue
		}
		assert.Contains(t, string(answer), tc.want)
	}
}

type notRunning struct{}

func (notRunning) RolledBack(context.Context, *release.Rollback) (projects, held int, err error) {
	return 0, 0, release.ErrNotRunning
}

func (notRunning) Deployed(context.Context, string, string) (int, error) {
	return 0, release.ErrNotRunning
}

// A commit the server does not run is refused with the reason; the tasks are
// marked all the same, so the deploy script goes on.
func TestDeploy_ACommitThatIsNotRunning(t *testing.T) {
	app := fiber.New()
	New(fakeDeployer{}).WithReleases(notRunning{}).RegisterRoutes(app)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(`{"env":"production","repo":"acme/app","sha":"a1"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(answer), `"release_refused":"this server does not run that commit`)
	assert.NotContains(t, string(answer), "release_projects")
}
