package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/tenant"
)

// failedRuns is what the fake store answers for the failed-run count; the
// distinctive number lets the access test see whether it leaked.
var failedRuns int64 = 4242

// RunnerCounts and FailedRuns make fakeStore a full admin.Storage for the
// System panel.
func (f *fakeStore) RunnerCounts(context.Context, time.Time) (model.RunnerCounts, error) {
	return model.RunnerCounts{Paired: 5, Online: 3}, nil
}

func (f *fakeStore) FailedRuns(context.Context, time.Time) (int64, error) { return failedRuns, nil }

// The panel shows the runner and failure numbers; with no Temporal probe the
// waiter and the failed workflows read as unknown, never as down or zero.
func TestAdmin_SystemPanel_ShowsNumbersAndUnknownWaiter(t *testing.T) {
	app, _ := newApp(t)
	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	for _, want := range []string{"System", "3 / 5", "4242", "unknown", "Temporal did not answer", "help-admin-system"} {
		require.Contains(t, body, want)
	}
	require.NotContains(t, body, ">down<")
}

// S2: the System panel is the owner's session only; a non-owner, the owner's
// API token and an area-limited sign-in get 404 and none of its numbers.
func TestAdmin_SystemPanel_OnlyOwnerOpens(t *testing.T) {
	app, tokens := newApp(t)
	_, tok, err := tokens.Create(tenant.Set(context.Background(), "owner"), &apitoken.CreateInput{Name: "t", Scopes: []string{"tasks:write"}})
	require.NoError(t, err)

	code, body := get(t, app, "/admin", map[string]string{"X-Test-User": "owner"})
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "4242")

	for name, hdr := range map[string]map[string]string{
		"non-owner":           {"X-Test-User": "other"},
		"owner, area-limited": {"X-Test-User": "owner", "X-Test-Areas": "home"},
		"owner's API token":   {"Authorization": "Bearer " + tok},
	} {
		status, page := get(t, app, "/admin", hdr)
		require.Equal(t, http.StatusNotFound, status, name)
		require.NotContains(t, page, "4242", name)
	}
}
