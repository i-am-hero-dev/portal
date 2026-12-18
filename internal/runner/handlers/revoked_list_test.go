package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// HERO-245: a revoked runner is not listed (nor read) unless ?revoked=1.
func TestRunnersPage_RevokedHiddenUntilAsked(t *testing.T) {
	e := newEnv(t)
	p := e.pair(t)
	e.decide(t, p.Code, true)
	_, got := e.poll(t, p.Secret)
	status, body := e.do(t, jsonReq("/api/runner/v1/hello", helloOK, got.Token))
	require.Equal(t, http.StatusOK, status, body)
	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Len(t, rs, 1)

	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "owner"))
	require.Contains(t, body, "macbook")
	require.NotContains(t, body, "revoked (")

	status, _ = e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/revoke", nil, "owner"))
	require.Equal(t, http.StatusOK, status)

	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "owner"))
	require.NotContains(t, body, "macbook", "revoked runner is hidden by default")
	require.NotContains(t, body, "REVOKED")
	require.Contains(t, body, "revoked (1)")

	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners?revoked=1", nil, "owner"))
	require.Contains(t, body, "macbook")
	require.Contains(t, body, "REVOKED")
	require.Contains(t, body, "hide revoked")

	status, _ = e.do(t, formReq(http.MethodGet, "/settings/runners?revoked=banana", nil, "owner"))
	require.Equal(t, http.StatusUnprocessableEntity, status)
}
