package handlers_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// A session is read, written to and answered only by the person it runs for.
func TestSharedTenant_ASessionIsItsOwners(t *testing.T) {
	a := newApprovalEnv(t)
	carol := func(r *http.Request) { r.Header.Set("X-Test-Person", "carol") }
	page := formReq(http.MethodGet, "/runner-sessions/"+a.run, nil, "alice")
	carol(page)
	code, body := a.do(t, page)
	require.Equal(t, http.StatusForbidden, code)
	require.NotContains(t, body, approvalSession)
	code, _ = a.send(t, "alice", "messages", hex(), "do something else", 1, carol)
	require.Equal(t, http.StatusForbidden, code)
	code, _ = a.send(t, "alice", "retry", hex(), "", 1, carol)
	require.Equal(t, http.StatusForbidden, code)
	answer := pageReq("/runner-sessions/"+a.run+"/approvals", url.Values{"handle": {strings.Repeat("ab", 32)}, "decision": {model.Allow}, "epoch": {"1"}}, "alice")
	carol(answer)
	code, body = a.do(t, answer)
	require.Equal(t, http.StatusForbidden, code, body)
	require.Contains(t, body, "another member's machine")
}
