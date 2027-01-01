package handlers_test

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

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/handlers"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// echoSvc runs the real payload validation and records the input.
type echoSvc struct{ got *agentevent.IngestInput }

func (e *echoSvc) Ingest(_ context.Context, in *agentevent.IngestInput) (*agentevent.IngestResult, error) {
	if _, err := model.ParseHook(in.Payload); err != nil {
		return nil, err
	}
	e.got = in
	return &agentevent.IngestResult{TaskKey: "HERO-1"}, nil
}

func newApp(svc agentevent.Service) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		if xe, ok := err.(*errx.Error); ok {
			return c.Status(errx.HTTPStatus(xe)).SendString(xe.Error())
		}
		if fe, ok := err.(*fiber.Error); ok {
			return c.Status(fe.Code).SendString(fe.Message)
		}
		return c.Status(500).SendString(err.Error())
	}})
	handlers.New(svc).RegisterRoutes(app)
	return app
}

func post(t *testing.T, app *fiber.App, body, machine string) (status int, text string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-events", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(handlers.MachineHeader, machine)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(out)
}

func TestHandler_Accepts202WithTypedBody(t *testing.T) {
	svc := &echoSvc{}
	code, body := post(t, newApp(svc), `{"session_id":"s1","hook_event_name":"Stop","extra":{"x":1}}`, "  mac  ")
	assert.Equal(t, http.StatusAccepted, code)
	assert.JSONEq(t, `{"stored":true,"task_key":"HERO-1"}`, body)
	assert.Equal(t, "mac", svc.got.Machine)
	assert.Contains(t, svc.got.Payload, "extra", "unknown fields are kept")
}

func TestHandler_MachineLabelIsCapped(t *testing.T) {
	svc := &echoSvc{}
	post(t, newApp(svc), `{"session_id":"s1"}`, strings.Repeat("m", 200))
	assert.Len(t, svc.got.Machine, model.MaxMachineLen)
}

func TestHandler_RejectsBadBodies(t *testing.T) {
	app := newApp(&echoSvc{})
	big := `{"session_id":"s1","blob":"` + strings.Repeat("a", handlers.MaxBodyBytes) + `"}`
	code, _ := post(t, app, big, "")
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)

	for name, body := range map[string]string{
		"missing session": `{"hook_event_name":"Stop"}`,
		"not json":        `nope`,
		"array":           `[1]`,
		"null":            `null`,
	} {
		code, _ := post(t, app, body, "")
		assert.Equal(t, http.StatusUnprocessableEntity, code, name)
	}
}
