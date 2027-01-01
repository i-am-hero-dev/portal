package handlers_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

const helloHead = `{"version":"v1","protocol":1,"maxRuns":2,"minFreeGB":20,"freeGB":120`

// Hello stores the profiles (name and whether the folder exists), repairs odd
// names, refuses a list longer than the limit, and an older runner that sends
// none stores none.
func TestHello_StoresTheClaudeProfiles(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "owner")

	body := helloHead + `,"profiles":[{"name":"default","exists":true},{"name":"wo\u0007rk","exists":false}]}`
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", body, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Equal(t, []model.Profile{{Name: "default", Exists: true}, {Name: "wo rk", Exists: false}}, rs[0].Status.Profiles)

	many := strings.Repeat(`{"name":"p","exists":true},`, model.MaxProfiles+1)
	code, _ = e.do(t, jsonReq("/api/runner/v1/hello", helloHead+`,"profiles":[`+strings.TrimSuffix(many, ",")+`]}`, tok))
	require.NotEqual(t, http.StatusOK, code, "too many profiles are refused")

	code, resp = e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err = e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Empty(t, rs[0].Status.Profiles, "an older runner reports none")
}

// The account of a profile is stored masked: a runner that sent the raw
// address (an old or modified one) still gets it hidden by the hub.
func TestHello_AccountIsStoredMasked(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "owner")
	body := helloHead + `,"profiles":[{"name":"default","exists":true,"login":"in","email":"alice.private@example.com","org":"alice.private@example.com's Organization","plan":"max_20x"},{"name":"old","exists":true,"login":"out"}]}`
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", body, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	got := rs[0].Status.Profiles
	require.Len(t, got, 2)
	require.Equal(t, "a***@example.com", got[0].Email)
	require.Equal(t, "a***@example.com's Organization", got[0].Org)
	require.Equal(t, "max_20x", got[0].Plan)
	require.Equal(t, model.LoginOut, got[1].Login)
	raw, err := json.Marshal(rs[0])
	require.NoError(t, err)
	require.NotContains(t, string(raw), "alice.private")
}
