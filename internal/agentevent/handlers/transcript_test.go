package handlers_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/handlers"
	"iamhero.dev/internal/agentevent/model"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// recordSvc records the upload it was given.
type recordSvc struct {
	body    []byte
	gzipped bool
	machine string
	called  bool
	err     error
}

func (r *recordSvc) Accept(_ context.Context, body []byte, isGzip bool, machine string) (*agentevent.TranscriptResult, error) {
	r.called, r.body, r.gzipped, r.machine = true, body, isGzip, machine
	if r.err != nil {
		return nil, r.err
	}
	return &agentevent.TranscriptResult{Linked: true}, nil
}

// transcriptApp mounts the route behind RequireAuth, like the hub does; a
// request carrying X-Test-Tenant stands in for a valid Bearer token.
func transcriptApp(svc agentevent.TranscriptWriter) *fiber.App {
	app := newApp(nil)
	app.Use(func(c fiber.Ctx) error {
		if t := c.Get("X-Test-Tenant"); t != "" {
			c.SetContext(tenant.Set(c.Context(), t))
		}
		return c.Next()
	})
	protected := app.Group("", authmw.RequireAuth())
	handlers.NewTranscript(svc).RegisterRoutes(protected)
	return app
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write([]byte(s))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func upload(t *testing.T, app *fiber.App, body []byte, encoding string, authed bool) (status int, text string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-sessions/transcript", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	req.Header.Set(handlers.MachineHeader, " mac ")
	if authed {
		req.Header.Set("X-Test-Tenant", "u1")
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(out)
}

const okBody = `{"session_id":"s1","turns":[{"at":"2026-11-26T10:00:00Z","role":"user","text":"hi"}]}`

func TestTranscriptHandler_RequiresAuth(t *testing.T) {
	svc := &recordSvc{}
	code, _ := upload(t, transcriptApp(svc), []byte(okBody), "", false)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.False(t, svc.called, "nothing reaches the service without a token")
}

// The handler hands the body over as it was sent: checking and cleaning it is
// the service's job, so the request does not decode what the job decodes again.
func TestTranscriptHandler_PassesTheBodyAsSent(t *testing.T) {
	for name, tc := range map[string]struct {
		body []byte
		enc  string
		gzip bool
	}{
		"plain": {[]byte(okBody), "", false},
		"gzip":  {gz(t, okBody), "gzip", true},
		"GZIP":  {gz(t, okBody), " GZIP ", true},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &recordSvc{}
			code, out := upload(t, transcriptApp(svc), tc.body, tc.enc, true)
			require.Equal(t, http.StatusAccepted, code, out)
			assert.JSONEq(t, `{"stored":true,"linked":true}`, out)
			assert.Equal(t, "mac", svc.machine)
			assert.Equal(t, tc.body, svc.body)
			assert.Equal(t, tc.gzip, svc.gzipped)
		})
	}
}

func TestTranscriptHandler_RefusesAnUnknownEncoding(t *testing.T) {
	svc := &recordSvc{}
	code, _ := upload(t, transcriptApp(svc), []byte(okBody), "br", true)
	assert.Equal(t, http.StatusUnsupportedMediaType, code)
	assert.False(t, svc.called)
}

func TestTranscriptHandler_ATooLargeBodyIs413(t *testing.T) {
	code, _ := upload(t, transcriptApp(&recordSvc{err: model.ErrBodyTooLarge}), gz(t, okBody), "gzip", true)
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)
}

func TestTranscriptHandler_ServiceErrorsKeepTheirStatus(t *testing.T) {
	code, _ := upload(t, transcriptApp(&recordSvc{err: errx.Validation("transcript has no turns")}), []byte(okBody), "", true)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
}
