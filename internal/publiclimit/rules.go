package publiclimit

import (
	"bytes"
	"encoding/json"
	pathpkg "path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// RunnerBudget are the requests a minute of one runner token: Beat those that say it is alive,
// API all others.
type RunnerBudget struct{ API, Beat int }

// DefaultRules are the limits of the public routes; runner holds those of one runner token.
//
// Limit is the bucket of anonymous traffic, counted per client IP. People
// behind one office NAT share it, so it is set far above what a team does in
// normal use and only stops scripts. UserLimit is the bucket of a signed-in
// user or API token: generous, because signed-in traffic is rarely a bot.
// Routes that carry their own credential (hook token, link token, runner
// token, GitHub installation) are also counted per credential, so one hook or
// link cannot be flooded whatever IPs it comes from. Authenticated areas have
// their own per-user plan limiter (package entitlements).
func DefaultRules(runner RunnerBudget) []Rule {
	return []Rule{
		// Pre-auth routes (Early): anonymous by nature, per IP with room for a NAT.
		{Name: "oauthstart", Limit: 120, Window: time.Minute, UserLimit: 600, Match: isOAuthStart},
		{Name: "magiclink", Limit: 30, Window: 10 * time.Minute, UserLimit: 60,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/auth/magic-link" },
			// One mailbox cannot be mail-bombed from many IPs.
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return emailOf(c), 5, time.Hour }, ExtraKind: "email"},
		{Name: "device", Limit: 300, Window: time.Minute, UserLimit: 600, Match: prefix("/auth/device")},
		{Name: "oauthreg", Limit: 30, Window: time.Hour, UserLimit: 120,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/oauth/register" }},
		{Name: "oauthtoken", Limit: 300, Window: time.Minute, UserLimit: 600,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/oauth/token" }},
		// The emailed link (GET) and its confirm form (POST) both guess codes.
		{Name: "magicverify", Limit: 60, Window: 10 * time.Minute, UserLimit: 120, Match: prefix("/auth/magic-link/verify")},
		// An invite link is opened signed out too; its token is 256 random bits,
		// so this only spares the database.
		{Name: "invite", Limit: 60, Window: 10 * time.Minute, UserLimit: 120, Match: prefix("/invite")},
		// Token-checked routes still cost a DB/Redis lookup (or a 6 MB body)
		// per request. Per IP loose, per credential tight.
		{Name: "vaultenroll", Limit: 30, Window: time.Hour, UserLimit: 120,
			Match: func(_, p string) bool { return p == "/api/vaults/enroll" }},
		{Name: "vaults", Limit: 600, Window: time.Minute, UserLimit: 1200, Match: prefix("/api/vaults/"),
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return bearer(c), 120, time.Minute }, ExtraKind: "token"},
		{Name: "uploads", Limit: 600, Window: time.Minute, UserLimit: 1200, Match: prefix("/uploads/"),
			Extra: func(c fiber.Ctx) (string, int, time.Duration) {
				return linkToken(c.Path(), "/uploads/"), 60, time.Minute
			}, ExtraKind: "link"},
		{Name: "downloads", Limit: 1200, Window: time.Minute, UserLimit: 2400, Match: prefix("/downloads/"),
			Extra: func(c fiber.Ctx) (string, int, time.Duration) {
				return linkToken(c.Path(), "/downloads/"), 120, time.Minute
			}, ExtraKind: "link"},
		// The hook posts on every tool call of every session, so this is the
		// only brake on the ingest (the plan limiter skips it): per hook token,
		// well above what a busy machine sends, below what a loop would.
		{Name: "agentevents", Limit: 600, Window: time.Minute, UserLimit: 3000,
			Match: func(m, p string) bool { return m == fiber.MethodPost && p == "/api/v1/agent-events" }},

		// Early rules: registered ahead of the session and token middlewares.
		// The IP bucket is only a flood backstop; the real key is the hook.
		{Name: "hooks", Early: true, Limit: 3000, Window: time.Minute, Match: prefix("/hooks/in/"),
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return hookToken(c.Path()), 120, time.Minute }, ExtraKind: "hook"},
		// GitHub delivers from a shared range, so per IP is per GitHub as a
		// whole: only a flood backstop. Real key: the app installation.
		{Name: "ghwebhook", Early: true, Limit: 6000, Window: time.Minute, Match: prefix("/api/v1/github/webhook"),
			Extra: func(c fiber.Ctx) (string, int, time.Duration) {
				return c.Get("X-GitHub-Hook-Installation-Target-ID"), 600, time.Minute
			}, ExtraKind: "installation"},
		// The CLI download offer is public (a new machine has no token yet).
		{Name: "clilatest", Early: true, Limit: 120, Window: time.Minute, Match: prefix("/api/v1/cli/latest")},
		{Name: "hooklogin", Early: true, Limit: 60, Window: time.Minute, Match: prefix("/api/hooklogin/")},
		{Name: "runnerpair", Early: true, Limit: 60, Window: time.Minute, Match: prefix("/api/runner/pair")},
		// A flood of bad tokens on /mcp is refused here, before the token
		// lookup. Every /mcp request is counted per IP (this stage cannot tell
		// good tokens from bad), so the bucket is loose (every session of one
		// machine shares it, and one home IP may hold several): the real client IP
		// comes from X-Real-IP set by the proxy (see apps/hub_proxy.go).
		{Name: "mcp", Early: true, Limit: 1200, Window: time.Minute,
			Match: func(_, p string) bool { return p == "/mcp" || strings.HasPrefix(p, "/mcp/") }},
		// Runners authenticate with their own token: one runner, one budget.
		{Name: "runnerapi", Early: true, Limit: 6000, Window: time.Minute,
			Match: func(m, p string) bool { return prefix("/api/runner/v1/")(m, p) && !isRunnerBeat(m, p) },
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return bearer(c), runner.API, time.Minute }, ExtraKind: "token"},
		// A busy runner that used up its budget is still there: without its beats the hub
		// would end its sessions as lost.
		{Name: "runnerbeat", Early: true, Limit: 6000, Window: time.Minute, Match: isRunnerBeat,
			Extra: func(c fiber.Ctx) (string, int, time.Duration) { return bearer(c), runner.Beat, time.Minute }, ExtraKind: "token"},
	}
}

// bearer is the Authorization bearer credential ("" when absent).
func bearer(c fiber.Ctx) string {
	tok, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(tok)
}

// linkToken is the token path segment after pre ("" when none).
func linkToken(raw, pre string) string {
	clean := pathpkg.Clean("/" + raw)
	i := strings.Index(strings.ToLower(clean), pre)
	if i < 0 {
		return ""
	}
	return strings.Trim(clean[i+len(pre):], "/")
}

func prefix(pre string) func(string, string) bool {
	return func(_, p string) bool { return strings.HasPrefix(p, pre) }
}

// isRunnerBeat matches what tells the hub that a runner and its runs are alive.
func isRunnerBeat(_, p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/runner/v1/")
	if !ok {
		return false
	}
	ok, _ = pathpkg.Match("runs/*/report", rest)
	return ok || rest == "hello"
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

// hookToken is the hook's token, its case kept, wherever "/hooks/in/" sits in any case.
// The path is cleaned first, like the router does: "/hooks//in/<token>" gives the same token.
func hookToken(raw string) string {
	clean := pathpkg.Clean("/" + raw)
	i := strings.Index(strings.ToLower(clean), "/hooks/in/")
	if i < 0 {
		return ""
	}
	return strings.Trim(clean[i+len("/hooks/in/"):], "/")
}
