package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/publiclimit"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/fiberzap"
)

// runnerApp is the access log and the early limiter as the hub puts them together, with
// room for two requests of one token and six of one IP.
func runnerApp(log *zap.Logger) *fiber.App {
	rules := publiclimit.DefaultRules(publiclimit.RunnerBudget{API: 2, Beat: 2})
	for i := range rules {
		if rules[i].Name == "runnerapi" {
			extra := rules[i].Extra
			rules[i].Limit = 6
			rules[i].Extra = func(c fiber.Ctx) (string, int, time.Duration) {
				token, _, window := extra(c)
				return token, 2, window
			}
		}
	}
	app := fiber.New()
	app.Use(fiberzap.New(log, nil))
	app.Use(publiclimit.NewEarly(entitlements.NewMemoryRateLimiter(nil), zap.NewNop(), rules))
	app.Use(func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	return app
}

func send(t *testing.T, app *fiber.App, path, token string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, http.NoBody)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
}

func TestAccessLog_TellsTheRunnersApart(t *testing.T) {
	t.Parallel()
	core, seen := observer.New(zapcore.InfoLevel)
	app := runnerApp(zap.New(sampled(core)))
	const path = "/api/runner/v1/lease"
	// The keys are the first 8 hex characters of each token's SHA-256, the case kept.
	for _, token := range []string{"Token-A", "Token-A", "Token-A", "token-b", "", "token-b"} {
		send(t, app, path, token)
	}
	send(t, app, "/API/Runner/V1/lease/", "token-b") // the IP's seventh
	send(t, app, "/api/v1/tasks", "token-b")

	want := []struct {
		runner  string
		status  int
		keyKind string
	}{
		{"30614f4c", 200, ""}, {"30614f4c", 200, ""}, {"30614f4c", 429, "token"},
		{"49e2bb7e", 200, ""}, {"", 200, ""}, {"49e2bb7e", 200, ""},
		{"49e2bb7e", 429, "ip"}, {"", 200, ""},
	}
	lines := seen.All()
	require.Len(t, lines, len(want), "one line for each request")
	for i, w := range want {
		f := lines[i].ContextMap()
		runner, _ := f["runner"].(string)
		kind, _ := f["keyKind"].(string)
		assert.Equal(t, w.runner, runner, "line %d", i)
		assert.EqualValues(t, w.status, f["status"], "line %d", i)
		assert.Equal(t, w.keyKind, kind, "line %d", i)
		for _, v := range f {
			s, _ := v.(string)
			assert.NotContains(t, strings.ToLower(s), "token-", "line %d", i)
		}
	}
	assert.Equal(t, fiberzap.RunnerLog, lines[0].LoggerName)
	assert.Empty(t, lines[7].LoggerName, "other routes are not runner lines")
}

// More runner requests in a second than zap's production sampling keeps, most of them
// refused, through the logger the hub builds. Its other lines are sampled as before.
func TestAccessLog_RunnerLinesAreNotSampled(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "log")
	log := newLogger("production", "info", out)
	app := runnerApp(log)
	for range 500 {
		send(t, app, "/api/runner/v1/lease", "Token-A")
		log.Info("another line")
	}
	raw, err := os.ReadFile(out) //nolint:gosec // the test's own file
	require.NoError(t, err)
	assert.Equal(t, 500, strings.Count(string(raw), `"logger":"`+fiberzap.RunnerLog+`"`))
	others := strings.Count(string(raw), "another line")
	assert.Positive(t, others)
	assert.Less(t, others, 500)
}
