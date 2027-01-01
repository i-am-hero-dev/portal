package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/release"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// releaseBucket is the stored release: the manifest that is there at the time of the
// read, none while it is empty, and links into the bucket.
func releaseBucket(t *testing.T, manifest *string) (*svcmocks.ReleaseStore, *svcmocks.ManifestReader) {
	t.Helper()
	store, manifests := svcmocks.NewReleaseStore(t), svcmocks.NewManifestReader(t)
	manifests.EXPECT().Read(mock.Anything).RunAndReturn(func(context.Context) (*release.Manifest, error) {
		if *manifest == "" {
			return nil, nil
		}
		var m release.Manifest
		if err := json.Unmarshal([]byte(*manifest), &m); err != nil {
			return nil, err
		}
		return &m, nil
	}).Maybe()
	store.EXPECT().URL(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key, _ string, _ bool) (string, error) {
			return "https://bucket.test/" + key, nil
		}).Maybe()
	return store, manifests
}

func cliApp(t *testing.T, manifest string, withUpdates bool) *fiber.App {
	t.Helper()
	h := handlers.New(nil, "https://hub.example.com", zap.NewNop())
	h.SetCLITeamID("TEAMFAKE01")
	if withUpdates {
		store, manifests := releaseBucket(t, &manifest)
		h.SetUpdates(service.NewUpdates(store, manifests, zap.NewNop()))
	}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterPublicRoutes(app)
	return app
}

func getCLI(t *testing.T, app *fiber.App, query string) (status int, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, handlers.PathCLILatest+query, http.NoBody), dockertool.RequestLimit)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

// The route is public: a machine without a token can ask. The wrapper script gets exactly version, sha256 and url for its platform.
func TestCLILatest(t *testing.T) {
	const manifest = `{"version":"bbbbbbb","publishedAt":"2026-12-12T12:00:00Z","files":{"darwin/arm64":{"key":"runner/b/iamhero-darwin-arm64","sha256":"abcd","sig":"s"},"linux/amd64":{"key":"runner/b/iamhero-linux-amd64","sha256":"ef01","sig":"s"}}}`
	app := cliApp(t, manifest, true)

	status, body := getCLI(t, app, "?platform=darwin/arm64")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"version":"bbbbbbb","sha256":"abcd","url":"https://bucket.test/runner/b/iamhero-darwin-arm64","team_id":"TEAMFAKE01"}`, body)

	status, body = getCLI(t, app, "?platform=linux/amd64")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"version":"bbbbbbb","sha256":"ef01","url":"https://bucket.test/runner/b/iamhero-linux-amd64"}`, body, "no team_id for linux")

	status, _ = getCLI(t, app, "?platform=linux/arm64")
	assert.Equal(t, http.StatusNotFound, status, "released, but not for this platform")
	status, _ = getCLI(t, app, "?platform=windows/amd64")
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	status, _ = getCLI(t, app, "?platform=darwin/arm64;rm")
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	status, _ = getCLI(t, app, "")
	assert.Equal(t, http.StatusUnprocessableEntity, status)
}

// A hub without a release bucket answers "not found", not a crash.
func TestCLILatest_NoReleases(t *testing.T) {
	status, _ := getCLI(t, cliApp(t, "", false), "?platform=darwin/arm64")
	assert.Equal(t, http.StatusNotFound, status)
	status, _ = getCLI(t, cliApp(t, "", true), "?platform=darwin/arm64")
	assert.Equal(t, http.StatusNotFound, status, "no manifest published yet")
}
