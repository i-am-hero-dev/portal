package handlers_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/push/handlers"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/push/testjob"
	"iamhero.dev/internal/push/testutil"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func b64(n int) string { return base64.RawURLEncoding.EncodeToString(make([]byte, n)) }

// env wires the real service over the in-memory store. The user comes from the
// X-User header (empty = signed out), standing in for the session.
type env struct {
	app   *fiber.App
	store *testutil.MemStore
	fake  *testutil.FakeSender
	jobs  *pushTestJobs
}

type pushTestJobs struct {
	queued testjob.Input
	last   map[string]testjob.Result // by user
}

func (j *pushTestJobs) Start(_ context.Context, in testjob.Input) error { j.queued = in; return nil }
func (j *pushTestJobs) Status(_ context.Context, in testjob.Input) (testjob.Result, bool, error) {
	if in != j.queued {
		return testjob.Result{}, false, errx.NotFound("test not found")
	}
	return testjob.Result{Sent: 1, At: time.Date(2026, 12, 22, 15, 4, 0, 0, time.UTC)}, true, nil
}

func (j *pushTestJobs) Pending(_ context.Context, _, userID string) (string, error) {
	if userID == j.queued.UserID {
		return j.queued.Key, nil
	}
	return "", nil
}

func (j *pushTestJobs) Last(_ context.Context, tenantID, userID string) (testjob.Result, bool, error) {
	r, ok := j.last[userID]
	return r, ok && tenantID == userID, nil
}

func newEnv(t *testing.T, enabled bool) *env {
	t.Helper()
	e := &env{store: &testutil.MemStore{}, fake: &testutil.FakeSender{Status: map[string]int{}}}
	var svc *service.Service
	if enabled {
		svc = service.New(e.store, e.fake, "PUBKEY", zap.NewNop())
	} else {
		svc = service.New(e.store, nil, "", zap.NewNop())
	}
	e.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := errx.HTTPStatus(err)
		if fe, ok := err.(*fiber.Error); ok { //nolint:errorlint // test handler, the error is returned unwrapped
			code = fe.Code
		}
		return c.Status(code).SendString(err.Error())
	}})
	// The hub's tenant middleware sets the tenant from the session; here from the header.
	// Fiber's c.Get aliases the request buffer; the in-memory store keeps values past the request, so copy.
	user := func(c fiber.Ctx) string { return strings.Clone(c.Get("X-User")) }
	e.app.Use(func(c fiber.Ctx) error {
		if u := user(c); u != "" {
			c.SetContext(tenant.Set(c.Context(), u))
		}
		return c.Next()
	})
	e.jobs = &pushTestJobs{}
	handlers.New(svc, user).WithTests(e.jobs).RegisterRoutes(e.app)
	return e
}

func (e *env) do(t *testing.T, method, path, user, contentType, body string, hdr ...string) (code int, out string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func subBody(endpoint string) string {
	return `{"endpoint":"` + endpoint + `","keys":{"p256dh":"` + b64(65) + `","auth":"` + b64(16) + `"}}`
}

const js = "application/json"

func TestHandler_RequiresSignIn(t *testing.T) {
	e := newEnv(t, true)
	for _, c := range []struct{ method, path string }{
		{"GET", "/push/panel"}, {"POST", "/push/subscriptions"}, {"DELETE", "/push/subscriptions"},
		{"DELETE", "/push/subscriptions/abc"}, {"POST", "/push/test"},
	} {
		code, _ := e.do(t, c.method, c.path, "", js, subBody("https://push.example/a"), "HX-Request", "true")
		assert.Equal(t, 401, code, c.method+" "+c.path)
	}
	assert.Zero(t, e.store.Count())
}

func TestHandler_Subscribe_Validation(t *testing.T) {
	e := newEnv(t, true)
	code, _ := e.do(t, "POST", "/push/subscriptions", "u1", "application/x-www-form-urlencoded", "endpoint=https://push.example/a")
	assert.Equal(t, 415, code, "a cross-site form cannot send JSON")
	code, _ = e.do(t, "POST", "/push/subscriptions", "u1", js, "{not json")
	assert.Equal(t, 422, code)
	for _, ep := range []string{"http://push.example/a", "https://169.254.169.254/latest", "https://localhost/x", ""} {
		code, _ = e.do(t, "POST", "/push/subscriptions", "u1", js, subBody(ep))
		assert.Equal(t, 422, code, ep)
	}
	code, _ = e.do(t, "POST", "/push/subscriptions", "u1", js, `{"endpoint":"https://push.example/a","keys":{"p256dh":"x","auth":"y"}}`)
	assert.Equal(t, 422, code, "keys of the wrong size")
	assert.Zero(t, e.store.Count())
}

func TestHandler_SubscribeUnsubscribeTest(t *testing.T) {
	e := newEnv(t, true)
	code, body := e.do(t, "POST", "/push/subscriptions", "u1", js, subBody("https://push.example/a"), "User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/120 Safari/537")
	require.Equal(t, 201, code, body)
	assert.Contains(t, body, `"id":"`)
	assert.Equal(t, 1, e.store.Count())

	code, body = e.do(t, "POST", "/push/test", "u1", js, "{}")
	require.Equal(t, 202, code, body)
	var queued struct {
		Key string `json:"key"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &queued))
	require.Equal(t, e.jobs.queued.Key, queued.Key)
	require.Equal(t, "u1", e.jobs.queued.UserID)
	code, body = e.do(t, "GET", "/push/test/"+queued.Key, "u1", "", "")
	require.Equal(t, 200, code, body)
	assert.JSONEq(t, `{"text":"last test: Sent to 1 device · 2026-12-22 15:04 UTC","sent":1,"gone":0,"failed":false}`, body, "the same line as after a reload")
	code, _ = e.do(t, "GET", "/push/test/"+queued.Key, "u2", "", "")
	assert.Equal(t, 404, code)

	code, body = e.do(t, "POST", "/push/test", "u2", js, "{}")
	assert.Equal(t, 422, code, "u2 has no device: %s", body)

	code, _ = e.do(t, "DELETE", "/push/subscriptions", "u2", js, `{"endpoint":"https://push.example/a"}`)
	assert.Equal(t, 204, code)
	assert.Equal(t, 1, e.store.Count(), "another user cannot drop u1's device")

	code, _ = e.do(t, "DELETE", "/push/subscriptions", "u1", js, `{"endpoint":"https://push.example/a"}`)
	assert.Equal(t, 204, code)
	assert.Zero(t, e.store.Count())
}

func TestHandler_Panel_ListsDevicesWithoutEndpoint(t *testing.T) {
	e := newEnv(t, true)
	endpoint := "https://push.example/secret-capability-url"
	code, _ := e.do(t, "POST", "/push/subscriptions", "u1", js, subBody(endpoint), "User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) AppleWebKit Chrome/120 Safari/537")
	require.Equal(t, 201, code)

	code, html := e.do(t, "GET", "/push/panel", "u1", "", "")
	require.Equal(t, 200, code)
	assert.Contains(t, html, `data-push-key="PUBKEY"`)
	assert.Contains(t, html, "Chrome on macOS")
	assert.Contains(t, html, `data-push-action="on"`)
	assert.Contains(t, html, `data-push-action="test"`)
	assert.NotContains(t, html, "secret-capability-url", "the endpoint is a capability URL")

	_, other := e.do(t, "GET", "/push/panel", "u2", "", "")
	assert.NotContains(t, other, `data-testid="push-device"`, "another user's devices are not listed")
}

// A reload shows how the last test went, to the person who sent it only.
func TestHandler_Panel_ShowsTheLastTest(t *testing.T) {
	e := newEnv(t, true)
	_, html := e.do(t, "GET", "/push/panel", "u1", "", "")
	assert.NotContains(t, html, "last test")

	e.jobs.last = map[string]testjob.Result{"u1": {Sent: 2, Failed: 1, At: time.Date(2026, 12, 22, 15, 4, 0, 0, time.UTC)}}
	_, html = e.do(t, "GET", "/push/panel", "u1", "", "")
	assert.Contains(t, html, "last test: Sent to 2 devices, 1 failed · 2026-12-22 15:04 UTC")
	_, html = e.do(t, "GET", "/push/panel", "u2", "", "")
	assert.NotContains(t, html, "last test")

	e.jobs.queued = testjob.Input{UserID: "u1", Key: "0123456789abcdef01234567"}
	_, html = e.do(t, "GET", "/push/panel", "u1", "", "")
	assert.Contains(t, html, `data-push-pending="0123456789abcdef01234567"`, "a reload during a test waits for it")
	_, html = e.do(t, "GET", "/push/panel", "u2", "", "")
	assert.Contains(t, html, `data-push-pending=""`)
}

func TestHandler_Panel_OffWithoutKeys(t *testing.T) {
	e := newEnv(t, false)
	code, html := e.do(t, "GET", "/push/panel", "u1", "", "")
	require.Equal(t, 200, code)
	assert.Contains(t, html, "push is not set up on this server")
	assert.NotContains(t, html, "data-push-action")
	code, _ = e.do(t, "POST", "/push/subscriptions", "u1", js, subBody("https://push.example/a"))
	assert.Equal(t, 422, code)
}

func TestHandler_RemoveDevice_NeedsHTMXAndOwner(t *testing.T) {
	e := newEnv(t, true)
	_, body := e.do(t, "POST", "/push/subscriptions", "u1", js, subBody("https://push.example/a"))
	id := body[strings.Index(body, `"id":"`)+6 : strings.LastIndex(body, `"`)]

	code, _ := e.do(t, "DELETE", "/push/subscriptions/"+id, "u1", "", "")
	assert.Equal(t, 400, code, "without HX-Request a cross-site request could trigger it")
	assert.Equal(t, 1, e.store.Count())

	code, html := e.do(t, "DELETE", "/push/subscriptions/"+id, "u2", "", "", "HX-Request", "true")
	assert.Equal(t, 200, code, "not found for u2 still renders u2's own panel")
	assert.NotContains(t, html, `data-testid="push-device"`)
	assert.Equal(t, 1, e.store.Count(), "u2 cannot remove u1's device")

	code, html = e.do(t, "DELETE", "/push/subscriptions/"+id, "u1", "", "", "HX-Request", "true")
	assert.Equal(t, 200, code)
	assert.Contains(t, html, `id="push-panel"`)
	assert.Zero(t, e.store.Count())
}
