package handlers_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func protocolLines(t *testing.T, e *env) []model.Check {
	t.Helper()
	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Len(t, rs, 1)
	var out []model.Check
	for _, c := range rs[0].Status.Doctor {
		if c.Name == "protocol" {
			out = append(out, c)
		}
	}
	return out
}

func TestHello_ProtocolVersionIsExchangedAndAnOlderRunnerOnlyWarns(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "owner")

	// helloOK has no "protocol": a runner from before the field. It still works.
	code, body := e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	require.Equal(t, http.StatusOK, code, body)
	var resp proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &resp))
	require.Equal(t, model.ProtocolVersion, resp.Protocol, "the hub tells its protocol")
	lines := protocolLines(t, e)
	require.Len(t, lines, 1, "the hub adds the line for a runner that cannot")
	require.Equal(t, model.CheckWarn, lines[0].Level)
	require.Contains(t, lines[0].Detail, "protocol 0")

	// The same runner updated: sends the current version, no warning.
	current := `{"version":"v1","protocol":` + string(rune('0'+model.ProtocolVersion)) + `,"maxRuns":2,"minFreeGB":20,"freeGB":120}`
	code, body = e.do(t, jsonReq("/api/runner/v1/hello", current, tok))
	require.Equal(t, http.StatusOK, code, body)
	require.Empty(t, protocolLines(t, e))
}
