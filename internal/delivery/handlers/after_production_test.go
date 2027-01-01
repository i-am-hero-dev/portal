package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/dockertool"
)

// noDatabase fails after the release line took the marker.
type noDatabase struct{ fakeDeployer }

func (noDatabase) Rollback(context.Context, delivery.Rollback) (*delivery.DeployResult, error) {
	return nil, errors.New("the database is away")
}

// noLine cannot store what runs on production, after the tasks were marked.
type noLine struct{ released }

func (*noLine) Deployed(context.Context, string, string) (int, error) {
	return 0, errors.New("the database is away")
}

// The numbers of a project are counted again once a marker has changed its production.
func TestDeploy_CountsAfterProduction(t *testing.T) {
	const back = `{"env":"production","repo":"acme/app","sha":"a1","rolled_back":["b2"]}`
	for name, tc := range map[string]struct {
		svc      Deployer
		releases Releases
		body     string
		want     int
	}{
		"a deploy":                             {fakeDeployer{}, &released{}, `{"env":"production","repo":"acme/app","sha":"a1"}`, 1},
		"an older script names no repo":        {fakeDeployer{}, &released{}, `{"env":" Production ","sha":"a1"}`, 1},
		"a deploy whose tasks were marked":     {fakeDeployer{}, notRunning{}, `{"env":"production","repo":"acme/app","sha":"a1"}`, 1},
		"a rollback":                           {fakeDeployer{}, &released{}, back, 1},
		"another environment":                  {fakeDeployer{}, &released{}, `{"env":"staging","repo":"acme/app","sha":"a1"}`, 0},
		"a rollback of another environment":    {fakeDeployer{}, &released{}, `{"env":"staging","sha":"a1","rolled_back":["b2"]}`, 0},
		"a late rollback that changed nothing": {fakeDeployer{}, notRunning{}, back, 0},
		"a deploy that failed halfway":         {fakeDeployer{}, &noLine{}, `{"env":"production","repo":"acme/app","sha":"a1"}`, 0},
		"a rollback that failed halfway":       {noDatabase{}, &released{}, back, 0},
	} {
		t.Run(name, func(t *testing.T) {
			app, counts := fiber.New(), 0
			New(tc.svc).WithReleases(tc.releases).WithAfterProduction(func(context.Context) { counts++ }).RegisterRoutes(app)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, tc.want, counts)
		})
	}
}
