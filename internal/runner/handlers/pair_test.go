package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

const helloOK = `{"version":"v0.1.0","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[{"name":"herdr","level":"ok","detail":"0.9.5"}]}`

func TestPairing_ApprovedTokenIsHandedOutOnceAndWorksOnlyOnRunnerAPI(t *testing.T) {
	e := newEnv(t)
	p := e.pair(t)

	code, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "pending", got.State)

	// The owner looks the code up (typed with a space and in lower case).
	status, body := e.do(t, formReq(http.MethodGet, "/settings/runners/code?code="+url.QueryEscape("  "+p.Code[:4]+" "+p.Code[5:]), nil, "owner"))
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, "Pair this machine?")
	require.Contains(t, body, "MacBook.local")

	require.Contains(t, e.decide(t, p.Code, true), "Approved")

	code, got = e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "approved", got.State)
	require.Regexp(t, `^ihrn_[A-Za-z0-9_-]{43}$`, got.Token)

	code, _ = e.poll(t, p.Secret)
	require.Equal(t, http.StatusGone, code, "the token is collected once")

	// The runner token works on the runner API and is bound to the owner.
	status, body = e.do(t, jsonReq("/api/runner/v1/hello", helloOK, got.Token))
	require.Equal(t, http.StatusOK, status, body)
	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Len(t, rs, 1)
	require.Equal(t, "macbook", rs[0].Name)
	require.Equal(t, "v0.1.0", rs[0].Status.Version)
	require.NotNil(t, rs[0].LastSeenAt)

	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "owner"))
	require.Contains(t, body, "ONLINE")
	require.Contains(t, body, "max 2 runs")

	// Another tenant sees nothing and cannot revoke it.
	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "stranger"))
	require.NotContains(t, body, "macbook")
	status, _ = e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/revoke", nil, "stranger"))
	require.Equal(t, http.StatusNotFound, status)

	// Revoked: the token stops working at once.
	status, _ = e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/revoke", nil, "owner"))
	require.Equal(t, http.StatusOK, status)
	status, _ = e.do(t, jsonReq("/api/runner/v1/hello", helloOK, got.Token))
	require.Equal(t, http.StatusUnauthorized, status)
}

func TestPairing_DeniedNeverGivesAToken(t *testing.T) {
	e := newEnv(t)
	p := e.pair(t)
	require.Contains(t, e.decide(t, p.Code, false), "Denied")
	code, got := e.poll(t, p.Secret)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "denied", got.State)
	require.Empty(t, got.Token)
	// A decided code cannot be approved afterwards.
	require.Contains(t, e.decide(t, p.Code, true), "already approved or denied")
	_, got = e.poll(t, p.Secret)
	require.Equal(t, "denied", got.State)
}

func TestPairing_UnknownCodeAndSecret(t *testing.T) {
	e := newEnv(t)
	require.Contains(t, e.decide(t, "ABCD-EFGH", true), "No machine is waiting")
	code, _ := e.poll(t, "not-a-secret")
	require.Equal(t, http.StatusGone, code)
	// The code from the screen is not the secret.
	p := e.pair(t)
	code, _ = e.poll(t, p.Code)
	require.Equal(t, http.StatusGone, code)
}

func TestPairing_BadNameRefused(t *testing.T) {
	e := newEnv(t)
	status, _ := e.do(t, jsonReq("/api/runner/pair", `{"name":"<img src=x>","host":"h"}`, ""))
	require.Equal(t, http.StatusUnprocessableEntity, status)
}

func TestPairing_StartIsRateLimited(t *testing.T) {
	e := newEnv(t)
	last := 0
	for range 11 {
		last, _ = e.do(t, jsonReq("/api/runner/pair", `{"name":"m","host":"h"}`, ""))
	}
	require.Equal(t, http.StatusTooManyRequests, last)
}

func TestRunnerAPI_RefusesOtherTokensAndBadStatus(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "ihr_someapitoken", "ihrn_unknown"} {
		status, _ := e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
		require.Equal(t, http.StatusUnauthorized, status, tok)
	}
	p := e.pair(t)
	e.decide(t, p.Code, true)
	_, got := e.poll(t, p.Secret)
	status, _ := e.do(t, jsonReq("/api/runner/v1/hello", `{"doctor":[{"name":"x","level":"<b>"}]}`, got.Token))
	require.Equal(t, http.StatusUnprocessableEntity, status)
}

func TestRunnersPage_EscapesMachineText(t *testing.T) {
	e := newEnv(t)
	code, raw := e.do(t, jsonReq("/api/runner/pair", `{"name":"m","host":"<img src=x onerror=alert(1)>"}`, ""))
	require.Equal(t, http.StatusCreated, code, raw)
	var evil proto.PairResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &evil))
	_, body := e.do(t, formReq(http.MethodGet, "/settings/runners/code?code="+evil.Code, nil, "owner"))
	require.NotContains(t, body, "<img src=x")
	require.Contains(t, body, "&lt;img src=x")

	p := e.pair(t)
	e.decide(t, p.Code, true)
	_, got := e.poll(t, p.Secret)
	status, _ := e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"<script>x</script>","doctor":[{"name":"<script>","level":"warn","detail":"<img src=x onerror=alert(1)>","fix":"[x](javascript:alert(1))"}]}`, got.Token))
	require.Equal(t, http.StatusOK, status)
	_, body = e.do(t, formReq(http.MethodGet, "/settings/runners", nil, "owner"))
	_, body, ok := strings.Cut(body, `id="runners-panel"`) // the layout has its own scripts
	require.True(t, ok)
	require.NotContains(t, body, "<script>")
	require.NotContains(t, body, "<img src=x")
	require.NotContains(t, body, `href="javascript`)
	require.Contains(t, body, "&lt;img src=x")
}
