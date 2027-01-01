//go:build integration

package storage_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/tenant"
)

// A session approved for Work only gets the same walls as a Work-only API
// token, through the real middleware chain.
func TestScopedSession_CannotReachHomeData(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	c := newChain(t)
	work := c.login(t, true)

	requireWorkWalls(t, c, work)

	// And an unlimited session sees Home and the inbox.
	full := c.login(t, false)
	for _, p := range []string{"/projects/" + c.homeProject, "/api/v1/tasks/" + c.homeTask, "/api/v1/inbox"} {
		code, _ := c.do(t, p, full)
		require.Equal(t, http.StatusOK, code, p)
	}
}

// requireWorkWalls checks what a cookie of a Work-only session opens and what it does not.
func requireWorkWalls(t *testing.T, c *chain, work *http.Cookie) {
	t.Helper()
	for _, p := range []string{
		"/projects/" + c.homeProject,                  // Home project page
		"/api/v1/tasks/" + c.homeTask,                 // Home task (API)
		"/tasks/" + c.homeTask,                        // Home task page
		"/tasks/" + c.homeTask + "/attachments",       // Home task's attachments
		"/projects/" + c.homeProject + "/attachments", // Home project's files
	} {
		code, _ := c.do(t, p, work)
		require.Equal(t, http.StatusNotFound, code, p)
	}

	code, body := c.do(t, "/api/v1/tasks?projectID="+c.workProject, work)
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "work task")
	code, body = c.do(t, "/api/v1/tasks?projectID="+c.homeProject, work)
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"data":[]}`, body, "the Home task list is empty for a Work-only session")

	code, _ = c.do(t, "/api/v1/inbox", work)
	require.Equal(t, http.StatusForbidden, code, "the inbox is add-only for a limited session")

	// Control: the same routes work for what is inside Work.
	for _, p := range []string{"/projects/" + c.workProject, "/api/v1/tasks/" + c.workTask, "/tasks/" + c.workTask + "/attachments"} {
		code, _ = c.do(t, p, work)
		require.Equal(t, http.StatusOK, code, p)
	}
}

// Revoking the session row ends the session on its very next request; a
// session with no row (created before this feature) keeps working.
func TestRevokedSessionRowIsSignedOut(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	c := newChain(t)
	cookie := c.login(t, true)
	requireWorkWalls(t, c, cookie) // the cookie that is revoked below is the limited, let in one

	owner := tenant.Set(context.Background(), c.user)
	rows, err := c.sessions.List(owner)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, c.sessions.Revoke(owner, c.user, rows[0].ID))

	code, _ := c.do(t, "/api/v1/tasks?projectID="+c.workProject, cookie)
	require.Equal(t, http.StatusUnauthorized, code)
	code, _ = c.do(t, "/projects/"+c.workProject, cookie)
	require.Equal(t, http.StatusUnauthorized, code, "and stays signed out")
}
