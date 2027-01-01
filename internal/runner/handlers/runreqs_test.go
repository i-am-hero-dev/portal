package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

// startTest queues a test-mode run as alice (no button on the page any more).
func (e *env) startTest(t *testing.T, task *taskmodel.Task) string {
	t.Helper()
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/test", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	return body
}

func (e *env) lease(t *testing.T, token string) (int, proto.Run) {
	t.Helper()
	code, body := e.do(t, jsonReq(proto.PathLease, `{}`, token))
	var r proto.Run
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &r))
	}
	return code, r
}

func (e *env) report(t *testing.T, token, runID, state string) (int, proto.ReportReply) {
	t.Helper()
	code, body := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, runID), `{"state":"`+state+`","sessionID":"1b9e2b7a-4c1d-4e8f-9a2b-3c4d5e6f7a8b","folder":"/srv/hero-runner/runs/x"}`, token))
	var out proto.ReportReply
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &out))
	}
	return code, out
}

func stored(t *testing.T, r *model.Run) *model.Run {
	t.Helper()
	got, err := lastRuns.Get(context.Background(), "alice", r.ID)
	require.NoError(t, err)
	return got
}
