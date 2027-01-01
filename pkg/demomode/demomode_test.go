package demomode_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/demomode"
)

func TestNextReset_IsTheNextTopOfTheHour(t *testing.T) {
	for name, tc := range map[string]struct{ now, want string }{
		"mid hour":      {"2026-12-01T10:17:30Z", "2026-12-01T11:00:00Z"},
		"on the hour":   {"2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"},
		"across a day":  {"2026-12-01T23:59:59Z", "2026-12-02T00:00:00Z"},
		"other zone in": {"2026-12-01T12:30:00+02:00", "2026-12-01T11:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tc.now)
			assert.NoError(t, err)
			assert.Equal(t, tc.want, demomode.NextReset(now).Format(time.RFC3339))
		})
	}
}

func TestActive_OnlyAfterWith(t *testing.T) {
	assert.False(t, demomode.Active(context.Background()))
	assert.True(t, demomode.Active(demomode.With(context.Background())))
}

func TestRestricted(t *testing.T) {
	for name, tc := range map[string]struct {
		method, path string
		want         bool
	}{
		"tokens page":           {"GET", "/settings/tokens", true},
		"tenants page":          {"GET", "/settings/tenants", true},
		"invite link":           {"POST", "/invite", true},
		"tokens create":         {"POST", "/settings/tokens", true},
		"tokens api":            {"POST", "/api/tokens", true},
		"runners":               {"GET", "/settings/runners/panel", true},
		"webhooks":              {"POST", "/settings/webhooks/out", true},
		"oauth consent":         {"POST", "/oauth/authorize", true},
		"profile":               {"GET", "/profile", true},
		"profile api":           {"PUT", "/auth/profile", true},
		"session revoke":        {"DELETE", "/auth/sessions/abc", true},
		"billing":               {"GET", "/billing", true},
		"billing api":           {"PUT", "/api/billing/subscription/tier", true},
		"push":                  {"POST", "/push/subscriptions", true},
		"github app callback":   {"GET", "/app/github/callback", true},
		"vault link":            {"GET", "/vault/open", true},
		"run secrets":           {"POST", "/projects/abc/settings/secrets", true},
		"reminder create":       {"POST", "/tasks/abc/gtd/reminders", true},
		"reminder api create":   {"POST", "/api/v1/tasks/abc/reminders", true},
		"access page":           {"GET", "/settings/access", true},
		"access code lookup":    {"GET", "/settings/access/code", true},
		"access decide":         {"POST", "/settings/access/decide", true},
		"old browsers url":      {"GET", "/settings/browsers", true},
		"approve page":          {"GET", "/approve", true},
		"approve device login":  {"POST", "/approve", true},
		"approve by code":       {"POST", "/approve/code", true},
		"run start":             {"POST", "/tasks/abc/runs/auto", true},
		"confirm proposed repo": {"POST", "/projects/abc/agent-routes/def/confirm", true},
		"reject proposed repo":  {"POST", "/projects/abc/agent-routes/def/reject", true},
		"delete repo rule":      {"DELETE", "/projects/abc/agent-routes/def", false},
		"runs may be read":      {"GET", "/tasks/abc/runs/xyz", false},
		"approvex is not it":    {"GET", "/approvex", false},
		"upper case":            {"GET", "/Settings/Tokens", true},
		"trailing slash":        {"GET", "/settings/tokens/", true},
		"dot segments":          {"GET", "/today/../settings/tokens", true},
		"percent escape":        {"GET", "/settings%2Ftokens", true},
		"double slash":          {"GET", "//settings/tokens", true},
		"reminders may be read": {"GET", "/api/v1/tasks/abc/reminders", false},
		"prod checks start":     {"POST", "/tasks/abc/prod-checks", true},
		"today":                 {"GET", "/today", false},
		"task page":             {"GET", "/t/HERO-1", false},
		"create task":           {"POST", "/api/v1/projects/abc/tasks", false},
		"theme":                 {"POST", "/settings/theme", false},
		"feedback to admin":     {"POST", "/feedback", false},
		"calibration":           {"GET", "/settings/calibration", false},
		"billingx is not it":    {"GET", "/billingx", false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, demomode.Restricted(tc.method, tc.path))
		})
	}
}
