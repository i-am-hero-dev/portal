package demomode

import (
	"net/url"
	pathpkg "path"
	"strings"
)

// RestrictedMessage is the 403 text of a blocked route. It says what the
// demo cannot do and what to do about it, as the plan errors do.
const RestrictedMessage = "this is not available in the shared demo: it changes your identity or reaches outside iamhero. Sign in to your own account to use it"

// blockedPrefixes are routes a demo session may not use at all (any method):
// everything that mints a credential, pairs a machine, talks to the outside
// world or changes who the account is. The demo plan already refuses the
// same things in the services (no tokens, runners, webhooks, push); this list
// makes the answer one clear 403 before any of that code runs and covers the
// pages that have no plan limit (profile email, billing, OAuth consent).
var blockedPrefixes = []string{
	"/settings/tokens", "/api/tokens", // API tokens and MCP keys
	"/settings/runners",                      // pairing a machine
	"/settings/access", "/settings/browsers", // the Access page (browsers, computers, tokens) and its old URL: the session list is the owner's
	"/settings/hook-login",                                          // approving a login mints an API token
	"/settings/webhooks",                                            // outbound and inbound webhooks
	"/oauth/authorize",                                              // OAuth consent for MCP clients
	"/mcp",                                                          // MCP endpoint (bearer tokens only, belt and braces)
	"/profile",                                                      // email, vaults, the session list
	"/auth/profile", "/auth/link", "/auth/sessions", "/auth/device", // identity and other devices
	"/billing", "/api/billing", // plan and tier changes
	"/push",                 // web push subscriptions
	"/vault", "/api/vaults", // vault file links
	"/github", "/app/github", // GitHub App install callback (mounted at /app/github/callback; it binds on GET, HERO-331)
	"/sessions",                                  // the owner's Claude Code sessions: messages reach their machines; the dispatcher calls a paid model
	"/admin",                                     // owner-only page; the gate already answers 404, this keeps the route classified
	"/approve",                                   // approving a device login (also /approve/code): would hand out a non-demo session on the demo tenant (HERO-264)
	"/pages", "/settings/pages", "/page-uploads", // agent-written HTML pages: a demo account has no agent token to publish one
}

// blockedContains block a route by a path segment anywhere in it (run
// secrets live under /projects/:id/settings/secrets).
var blockedContains = []string{"/settings/secrets"}

// blockedWrites are path segments that only block writes: the reminders list
// may be read, but creating one schedules an email or Telegram message; run
// pages may be read, but starting, stopping or taking over an agent run needs
// a paired machine, which the demo never has; prod checks make the hub send
// HTTP requests to URLs anyone can write into a demo task's scenarios; a
// scheduled session message would write into a real session of the machine;
// the owner's room post (and its retry) hands its text to every member
// session the same way; a demo account has no agent-made task whose review
// verdict it could reverse or accept.
var blockedWrites = []string{"/reminders", "/runs/", "/prod-checks", "/scheduled-messages", "/room/post", "/room/retry/", "/pages/", "/review/reverse", "/review/accept"}

// blockedRepoAnswers are the owner's answers to a repo an agent proposed
// (HERO-271): the demo has no machine and no agent to answer for, and the
// handler refuses the demo too. Only these two write paths of
// /projects/:id/agent-routes/:rid/ are blocked; adding and deleting rules
// stays open in the demo.
var blockedRepoAnswers = []string{"/confirm", "/reject"}

// Restricted reports whether a demo session may not call method path. Paths
// are normalised like the router sees them (case, "//", "..", trailing
// slash, %-escapes), so /Settings/Tokens/ is not a way around the list.
func Restricted(method, path string) bool {
	forms := []string{normalize(path)}
	if dec, err := url.PathUnescape(path); err == nil && dec != path {
		forms = append(forms, normalize(dec))
	}
	write := method != "GET" && method != "HEAD" && method != "OPTIONS"
	for _, f := range forms {
		for _, p := range blockedPrefixes {
			if f == p || strings.HasPrefix(f, p+"/") {
				return true
			}
		}
		for _, s := range blockedContains {
			if strings.Contains(f, s) {
				return true
			}
		}
		if write && strings.Contains(f, "/agent-routes/") {
			for _, suffix := range blockedRepoAnswers {
				if strings.HasSuffix(f, suffix) {
					return true
				}
			}
		}
		if write {
			for _, s := range blockedWrites {
				if strings.Contains(f, s) {
					return true
				}
			}
		}
	}
	return false
}

// normalize lower-cases, cleans and strips the trailing slash.
func normalize(p string) string {
	p = pathpkg.Clean("/" + strings.ToLower(p))
	return strings.TrimSuffix(p, "/")
}
