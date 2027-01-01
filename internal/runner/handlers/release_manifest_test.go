package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
)

// Both endpoints offer the release that is stored. Neither can read the object
// store: service.ReleaseStore only signs links.
func TestReleaseManifest_RequestsNeverReadTheBucket(t *testing.T) {
	manifest := ""
	store, manifests := releaseBucket(t, &manifest)
	e := newEnv(t, func(h *handlers.Handler) { h.SetUpdates(service.NewUpdates(store, manifests, zap.NewNop())) })
	token := e.pairAs(t, "alice")
	hello := strings.Replace(helloOK, "{", `{"platform":"linux/amd64",`, 1)
	offered := func() (cli, runner string) {
		code, body := e.do(t, httptest.NewRequest(http.MethodGet, handlers.PathCLILatest+"?platform=linux/amd64", http.NoBody))
		require.Equal(t, http.StatusOK, code, body)
		var latest handlers.CLILatestResponse
		require.NoError(t, json.Unmarshal([]byte(body), &latest))
		code, body = e.do(t, jsonReq("/api/runner/v1/hello", hello, token))
		require.Equal(t, http.StatusOK, code, body)
		var answer proto.HelloResponse
		require.NoError(t, json.Unmarshal([]byte(body), &answer))
		require.NotNil(t, answer.Update)
		return latest.Version, answer.Update.Version
	}

	for _, v := range []string{"aaaaaaa", "bbbbbbb"} {
		manifest = `{"version":"` + v + `","files":{"linux/amd64":{"key":"runner/` + v + `","sha256":"ab"}}}`
		cli, runner := offered()
		require.Equal(t, []string{v, v}, []string{cli, runner})
	}
}
