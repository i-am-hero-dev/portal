package handlers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
)

// The path a runner asks is served under its token and hands the runner to the service.
func TestEndedRuns_Route(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "team"}
	svc, runs := mocks.NewService(t), mocks.NewRunService(t)
	svc.EXPECT().Authenticate(mock.Anything, "token").Return(rn, nil).Once()
	runs.EXPECT().EndedRuns(mock.Anything, rn, []string{"a", "b"}).Return([]string{"b"}, nil).Once()
	h := handlers.New(svc, "https://example.com", zap.NewNop())
	h.SetRuns(runs)
	app := fiber.New()
	h.RegisterPublicRoutes(app)

	req := httptest.NewRequest(http.MethodPost, proto.PathEndedRuns, strings.NewReader(`{"runs":["a","b"]}`))
	req.Header.Set(fiber.HeaderAuthorization, "Bearer token")
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	res, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.JSONEq(t, `{"ended":["b"]}`, string(body))
}
