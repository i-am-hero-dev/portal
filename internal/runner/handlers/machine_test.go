package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// The machine a runner reports in hello is stored on the runner; a hello
// without it (an older runner) works and stores nothing; odd text is repaired
// and clipped, not refused.
func TestHello_StoresTheMachineIdentity(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "owner")
	body := `{"version":"v1","protocol":1,"maxRuns":2,"minFreeGB":20,"freeGB":120,` +
		`"machine":{"computer":"Studio\u0007 of Alice","user":"alice","model":"Mac Studio (Apple M2 Ultra)","os":"macOS 15.2"}}`
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", body, tok))
	require.Equal(t, http.StatusOK, code, resp)

	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.Len(t, rs, 1)
	m := rs[0].Status.Machine
	require.Equal(t, "Studio of Alice", m.Computer, "a control character became a space")
	require.Equal(t, "alice", m.User)
	require.Equal(t, "Mac Studio (Apple M2 Ultra)", m.Model)
	require.Equal(t, "macOS 15.2", m.OS)

	code, resp = e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err = e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	require.True(t, rs[0].Status.Machine.IsZero(), "an older runner reports none")
}
