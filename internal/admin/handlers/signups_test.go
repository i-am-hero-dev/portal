package handlers_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/apitoken"
	authmodel "iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// signupRows are the sign-ups the fake store serves, set by each test.
var signupRows []model.SignupRow

// SignupRows makes fakeStore a full admin.Storage for the Sign-ups panel.
func (f *fakeStore) SignupRows(context.Context, time.Time) ([]model.SignupRow, error) {
	return signupRows, nil
}

// seedSignups: 3 accounts today (two from one utm source, one from a
// referrer), one three days ago with a hostile source, one with no record.
func seedSignups() {
	now := utc.Now()
	signupRows = []model.SignupRow{
		{CreatedAt: now, Signup: &authmodel.Signup{Country: "ua", UTMSource: "newsletter"}},
		{CreatedAt: now, Signup: &authmodel.Signup{Country: "UA", UTMSource: "Newsletter"}},
		{CreatedAt: now, Signup: &authmodel.Signup{Country: "DE", Referrer: "https://news.example.com/a"}},
		{CreatedAt: now.AddDate(0, 0, -3), Signup: &authmodel.Signup{UTMSource: `<script>alert(1)</script>`}},
		{CreatedAt: now.AddDate(0, 0, -5)},
		{CreatedAt: now.AddDate(0, 0, -40), Signup: &authmodel.Signup{UTMSource: "too-old"}},
	}
}

// The panel groups by source and country, counts accounts with no record,
// leaves out accounts older than 30 days, and escapes visitor text.
func TestAdmin_SignupsPanel_GroupsAndEscapes(t *testing.T) {
	app, _ := newApp(t)
	seedSignups()
	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	for _, want := range []string{"Sign-ups", "newsletter", "news.example.com", "direct", "no record", "UA", "DE", "help-admin-signups"} {
		require.Contains(t, body, want)
	}
	require.NotContains(t, body, "too-old", "older than 30 days")
	require.NotContains(t, body, "<script>alert", "visitor text is never live markup")
	require.Contains(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;")
}

// With no sign-ups the panel says so instead of drawing empty groups.
func TestAdmin_SignupsPanel_Empty(t *testing.T) {
	app, _ := newApp(t)
	signupRows = nil
	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "no sign-ups in the last 30 days")
}

// S2: the sign-ups panel is the owner's session only; a non-owner, the
// owner's API token and an area-limited sign-in get 404 and no sign-up data.
func TestAdmin_SignupsPanel_OnlyOwnerOpens(t *testing.T) {
	app, tokens := newApp(t)
	seedSignups()
	_, tok, err := tokens.Create(tenant.Set(context.Background(), "owner"), &apitoken.CreateInput{Name: "t", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "newsletter")

	for name, hdr := range map[string]map[string]string{
		"non-owner":           {"X-Test-User": "other"},
		"owner, area-limited": {"X-Test-User": "owner", "X-Test-Areas": "home"},
		"owner's API token":   {"Authorization": "Bearer " + tok},
	} {
		status, page := get(t, app, "/admin", hdr)
		require.Equal(t, http.StatusNotFound, status, name)
		require.False(t, strings.Contains(page, "newsletter"), name)
	}
}
