package handlers_test

import (
	"bytes"
	"compress/gzip"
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
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// recordSvc records the transcript it was given.
type recordSvc struct {
	got     *model.TranscriptInput
	machine string
}

func (r *recordSvc) Save(_ context.Context, in *model.TranscriptInput, machine string) (*agentevent.TranscriptResult, error) {
	r.got, r.machine = in, machine
	return &agentevent.TranscriptResult{Turns: len(in.Turns), Linked: true}, nil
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
	assert.Nil(t, svc.got, "nothing reaches the service without a token")
}

func TestTranscriptHandler_AcceptsPlainAndGzipBodies(t *testing.T) {
	for name, tc := range map[string]struct {
		body []byte
		enc  string
	}{
		"plain": {[]byte(okBody), ""},
		"gzip":  {gz(t, okBody), "gzip"},
		"GZIP":  {gz(t, okBody), " GZIP "},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &recordSvc{}
			code, out := upload(t, transcriptApp(svc), tc.body, tc.enc, true)
			require.Equal(t, http.StatusAccepted, code, out)
			assert.JSONEq(t, `{"stored":true,"turns":1,"linked":true}`, out)
			assert.Equal(t, "mac", svc.machine)
			assert.Equal(t, "hi", svc.got.Turns[0].Text)
		})
	}
}

func TestTranscriptHandler_RejectsBadBodies(t *testing.T) {
	app := transcriptApp(&recordSvc{})
	for name, tc := range map[string]struct {
		body []byte
		enc  string
		want int
	}{
		"not json":       {[]byte("nope"), "", http.StatusUnprocessableEntity},
		"broken gzip":    {[]byte("not gzip at all"), "gzip", http.StatusUnprocessableEntity},
		"unknown coding": {[]byte(okBody), "br", http.StatusUnsupportedMediaType},
	} {
		t.Run(name, func(t *testing.T) {
			code, _ := upload(t, app, tc.body, tc.enc, true)
			assert.Equal(t, tc.want, code)
		})
	}
}

// A zip bomb is tiny on the wire and huge once inflated; the handler must
// stop reading at the cap instead of inflating it.
func TestTranscriptHandler_ZipBombIsRefused(t *testing.T) {
	svc := &recordSvc{}
	huge := `{"session_id":"s1","pad":"` + strings.Repeat("a", model.MaxTranscriptBytes+1024) + `"}`
	body := gz(t, huge)
	require.Less(t, len(body), 64<<10, "the bomb is small on the wire")
	code, _ := upload(t, transcriptApp(svc), body, "gzip", true)
	assert.Equal(t, http.StatusRequestEntityTooLarge, code)
	assert.Nil(t, svc.got)

	// Just under the cap still works.
	ok := `{"session_id":"s1","turns":[{"at":"2026-11-26T10:00:00Z","role":"user","text":"hi"}],"pad":"` +
		strings.Repeat("a", model.MaxTranscriptBytes-1024) + `"}`
	code, out := upload(t, transcriptApp(svc), gz(t, ok), "gzip", true)
	assert.Equal(t, http.StatusAccepted, code, out)
}

func TestTranscriptHandler_ServiceErrorsKeepTheirStatus(t *testing.T) {
	app := transcriptApp(failSvc{})
	code, _ := upload(t, app, []byte(okBody), "", true)
	assert.Equal(t, http.StatusUnprocessableEntity, code)
}

type failSvc struct{}

func (failSvc) Save(context.Context, *model.TranscriptInput, string) (*agentevent.TranscriptResult, error) {
	return nil, errx.Validation("transcript has no turns")
}
