package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/dispatch"
	"iamhero.dev/pkg/dockertool"
)

type dispatchQueue struct {
	job dispatch.Job
}

func (d dispatchQueue) Start(context.Context, string, bson.ObjectID) (*dispatch.Job, error) {
	return &dispatch.Job{ID: d.job.ID, State: dispatch.Pending}, nil
}

func (d dispatchQueue) Status(_ context.Context, _ string) (*dispatch.Job, error) {
	return &d.job, nil
}

func TestDispatchRequestReturnsJobThenReadsResult(t *testing.T) {
	id := bson.NewObjectID()
	queue := dispatchQueue{job: dispatch.Job{ID: id, State: dispatch.Completed, Result: &dispatch.Result{Reply: "Delivered."}}}
	app := fiber.New()
	NewAllSessions(nil, nil, nil).WithDispatcher(queue).RegisterRoutes(app)
	req := httptest.NewRequest(http.MethodPost, "/sessions/dispatch", strings.NewReader("instruction=Run+tests"))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationForm)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	pending, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(pending), `hx-trigger="every 2s, fresh-refresh"`)
	require.Contains(t, string(pending), "/sessions/dispatch/"+id.Hex())
	require.NoError(t, resp.Body.Close())
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/sessions/dispatch/"+id.Hex(), nil), dockertool.RequestLimit)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	done, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(done), "Delivered.")
	require.NotContains(t, string(done), "hx-trigger")
	require.NotContains(t, string(done), "<form")
	require.NoError(t, resp.Body.Close())
}

func TestDispatchFailedJobWithoutResultShowsAStatus(t *testing.T) {
	id := bson.NewObjectID()
	app := fiber.New()
	NewAllSessions(nil, nil, nil).WithDispatcher(dispatchQueue{job: dispatch.Job{ID: id, State: dispatch.Failed}}).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/sessions/dispatch/"+id.Hex(), nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "The dispatch did not finish.")
	require.Contains(t, string(body), "t-form-error")
	require.NotContains(t, string(body), "hx-trigger")
}
