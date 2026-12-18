package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/apitoken"
	authmodel "iamhero.dev/internal/auth/model"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// details are the user pages the fake store serves, set by each test.
var details = map[string]*model.UserDetail{}

// UserDetail makes fakeStore a full admin.Storage for the user page.
func (f *fakeStore) UserDetail(_ context.Context, id string) (*model.UserDetail, error) {
	d, ok := details[id]
	if !ok {
		return nil, errx.NotFound("user not found")
	}
	return d, nil
}

func seedDetail() {
	details = map[string]*model.UserDetail{
		"u1": {
			User:        model.User{ID: "u1", Email: "alice@example.org", Plan: bmodel.PlanFree, RateTier: bmodel.RateSimple, Tasks: 7},
			DisplayName: "Alice",
			Providers:   []string{"github"},
			Projects:    2, Runners: 1, Tokens: 3,
			Signup: &authmodel.Signup{
				Provider: "github", IP: "203.0.113.7", Country: "UA",
				Referrer: "https://news.example.com/post", UTMSource: "x",
			},
		},
		"u2": {
			User:        model.User{ID: "u2", Email: "<img src=x onerror=alert(1)>@example.org", Plan: bmodel.PlanFree, RateTier: bmodel.RateSimple},
			DisplayName: `<script>alert(1)</script>`,
			Signup: &authmodel.Signup{
				Provider: "email", IP: "203.0.113.8", UserAgent: `"><svg onload=alert(1)>`,
				Referrer: `javascript:alert(1)`, Landing: `/x"><b>y</b>`, UTMCampaign: `<iframe src=//evil.example>`,
			},
		},
	}
}

// S1: the page shows the sign-up record and the counts.
func TestAdminUserPage_ShowsSignupRecordAndCounts(t *testing.T) {
	app, _ := newApp(t)
	seedDetail()
	code, body := get(t, app, "/admin/users/u1", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	for _, want := range []string{"alice@example.org", "203.0.113.7", "UA", "https://news.example.com/post", "utm_source", "github", "Alice", "plan use could not be read"} {
		require.Contains(t, body, want)
	}
}

// Text from the visitor's browser comes out as text on the page of a user.
func TestAdminUserPage_EscapesVisitorText(t *testing.T) {
	app, _ := newApp(t)
	seedDetail()
	code, body := get(t, app, "/admin/users/u2", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	for _, live := range []string{"<img src=x", "<script>alert", "<svg onload", "<iframe", "<b>y</b>"} {
		require.NotContains(t, body, live)
	}
	require.Contains(t, body, "&lt;img src=x onerror=alert(1)&gt;")
	require.Contains(t, body, "javascript:alert(1)", "shown as text")
	require.NotContains(t, body, `href="javascript:`, "never a link")
}

// S3: the page of a user, and a user that does not exist, are closed to
// everyone but the owner's browser session. The list link points at the page.
func TestAdminUserPage_OnlyOwnerOpens(t *testing.T) {
	app, tokens := newApp(t)
	seedDetail()
	_, tok, err := tokens.Create(tenant.Set(context.Background(), "owner"), &apitoken.CreateInput{Name: "t", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	for name, hdr := range map[string]map[string]string{
		"non-owner":           {"X-Test-User": "other"},
		"not signed in":       nil,
		"owner, area-limited": {"X-Test-User": "owner", "X-Test-Areas": "home"},
		"owner's API token":   {"Authorization": "Bearer " + tok},
		"session + token":     {"X-Test-User": "owner", "Authorization": "Bearer " + tok},
	} {
		code, body := get(t, app, "/admin/users/u1", hdr)
		require.Equal(t, http.StatusNotFound, code, name)
		require.NotContains(t, body, "203.0.113.7", name)
	}
	code, _ := get(t, app, "/admin/users/nope", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusNotFound, code, "unknown user")

	code, list := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, list, `href="/admin/users/u1"`)
}
