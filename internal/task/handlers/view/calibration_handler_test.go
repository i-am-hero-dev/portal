package view

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

func TestCalibrationHandler_RendersPage(t *testing.T) {
	cal := model.ComputeCalibration([]*model.Task{{Verdicts: []model.ScenarioVerdict{
		{ID: "S1", Verdict: "accepted", Claimed: "pass/test", Agent: "planner", Confidence: 85},
	}}})
	app := fiber.New()
	reader := mocks.NewCalibrationReader(t)
	reader.EXPECT().Calibration(mock.Anything).Return(cal, nil)
	NewCalibrationHandler(reader).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest("GET", "/settings/calibration", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 200, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "planner")
}
