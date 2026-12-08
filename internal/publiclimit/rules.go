package publiclimit

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// DefaultRules are the limits of the public routes. Numbers are per client
// IP; they are loose for people (a human never reaches them) and tight for
// scripts. Authenticated areas have their own per-user limiter.
func DefaultRules() []Rule {
	return []Rule{
		{Name: "oauthstart", Limit: 30, Window: time.Minute, Match: isOAuthStart},
		{Name: "magiclink", Limit: 10, Window: 10 * time.Minute,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/auth/magic-link" },
			// One mailbox cannot be mail-bombed from many IPs.
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return emailOf(c), 5, time.Hour }},
		{Name: "device", Limit: 60, Window: time.Minute, Match: prefix("/auth/device")},
		{Name: "oauthreg", Limit: 10, Window: time.Hour,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/oauth/register" }},
		{Name: "oauthtoken", Limit: 60, Window: time.Minute,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/oauth/token" }},
		{Name: "hooks", Limit: 300, Window: time.Minute, Match: prefix("/hooks/in/"),
			// One hook cannot be flooded either, whatever IPs it comes from.
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return hookToken(c.Path()), 60, time.Minute }},
		{Name: "runnerpair", Limit: 20, Window: time.Minute, Match: prefix("/api/runner/pair")},
		{Name: "runnerapi", Limit: 1200, Window: time.Minute, Match: prefix("/api/runner/v1/")},
	}
}

func prefix(pre string) func(string, string) bool {
	return func(_, p string) bool { return strings.HasPrefix(p, pre) }
}

// authLocal are /auth/<x> routes that are not a provider start or callback:
// they are for signed-in users or have their own rule.
var authLocal = map[string]bool{
	"profile": true, "logout": true, "sessions": true, "link": true,
	"device": true, "magic-link": true,
}

// isOAuthStart matches /auth/:provider and /auth/:provider/callback.
func isOAuthStart(_, p string) bool {
	rest, ok := strings.CutPrefix(p, "/auth/")
	if !ok || rest == "" {
		return false
	}
	first, _, _ := strings.Cut(rest, "/")
	return !authLocal[first]
}

// emailOf reads the email of a magic-link request, form or JSON.
func emailOf(c fiber.Ctx) string {
	if strings.Contains(c.Get(fiber.HeaderContentType), "json") {
		var b struct {
			Email string `json:"email"`
		}
		if json.NewDecoder(bytes.NewReader(c.Body())).Decode(&b) != nil {
			return ""
		}
		return strings.TrimSpace(b.Email)
	}
	return strings.TrimSpace(c.FormValue("email"))
}

// hookToken is the hook's token from the raw path, its case kept (tokens are
// case-sensitive) wherever "/hooks/in/" sits in any case.
func hookToken(raw string) string {
	i := strings.Index(strings.ToLower(raw), "/hooks/in/")
	if i < 0 {
		return ""
	}
	return strings.Trim(raw[i+len("/hooks/in/"):], "/")
}
