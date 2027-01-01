package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func send(t *testing.T, r Releases, body string) (code int, text string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	New(fakeDeployer{}).WithReleases(r).RegisterRoutes(app)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/deploys", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(answer)
}

func TestDeploy_Rollback(t *testing.T) {
	var got released
	code, answer := send(t, &got, `{"env":"production","repo":"acme/app","sha":"a1","rolled_back":["c3","b2"],"rollback_id":"r-1"}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, released{"r-1: acme/app back to a1 without c3 b2"}, got)
	assert.JSONEq(t, `{"tasks":[],"rolled_back":["DEMO-1"],"release_projects":1,"release_held":0}`, answer, "taken, but nothing is on hold: said, not left out")

	// Another environment has tasks, but no release line.
	got = nil
	_, answer = send(t, &got, `{"env":"staging","repo":"acme/app","sha":"a1","rolled_back":["b2"]}`)
	assert.Empty(t, got)
	assert.JSONEq(t, `{"tasks":[],"rolled_back":["DEMO-1"]}`, answer)

	code, _ = send(t, &got, `{"env":"production","repo":"acme/app","sha":"a1","commits":["a1"],"rolled_back":["b2"]}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Empty(t, got)

	// The marker of a deploy does not speak of a rollback: the script reads that.
	_, answer = send(t, &got, `{"env":"production","repo":"acme/app","sha":"a1"}`)
	assert.NotContains(t, answer, "rolled_back")
}

// A late marker, when a newer commit runs again, changes no task.
func TestDeploy_RollbackToACommitThatIsNotRunning(t *testing.T) {
	code, answer := send(t, notRunning{}, `{"env":"production","repo":"acme/app","sha":"a1","rolled_back":["b2"]}`)
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, answer, `"rolled_back":[]`)
	assert.Contains(t, answer, `"release_refused":"this server does not run that commit`)
}
