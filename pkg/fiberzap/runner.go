package fiberzap

import (
	"crypto/sha256"
	"encoding/hex"
	pathpkg "path"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// RunnerLog names the logger of the runner routes' access lines. They are counted per
// runner, so the application must not sample them.
const RunnerLog = "runner_access"

// refusedKey is the fiber local Refused writes.
type refusedKey struct{}

type refusal struct{ limiter, keyKind string }

// Refused notes which rate limit refused the request. The status is rendered only after
// this middleware returns, so its line takes it from here.
func Refused(c fiber.Ctx, limiter, keyKind string) {
	c.Locals(refusedKey{}, refusal{limiter, keyKind})
}

// runnerRoute matches as the router does: any case, no doubled or trailing slashes.
func runnerRoute(path string) bool {
	return strings.HasPrefix(pathpkg.Clean("/"+strings.ToLower(path)), "/api/runner/v1/")
}

// runnerKey tells the runners apart without their tokens: the start of the SHA-256 of the
// bearer token as it was sent. "" without one.
func runnerKey(c fiber.Ctx) string {
	token, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
	if token = strings.TrimSpace(token); !ok || token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:4])
}

// forRoute adds what only some requests have to their line and picks its logger.
func forRoute(c fiber.Ctx, log, runner *zap.Logger, fields []zap.Field) (*zap.Logger, []zap.Field) {
	if r, ok := c.Locals(refusedKey{}).(refusal); ok {
		fields = append(fields, zap.String("limiter", r.limiter), zap.String("keyKind", r.keyKind))
	}
	if !runnerRoute(c.Path()) {
		return log, fields
	}
	if key := runnerKey(c); key != "" {
		fields = append(fields, zap.String("runner", key))
	}
	return runner, fields
}
