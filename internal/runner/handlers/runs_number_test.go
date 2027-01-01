package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The number of a report passes through the endpoint both ways, so the runner
// learns that the hub knows numbers and that a copy changed nothing.
func TestRuns_AReportWithItsNumber(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.startTest(t, tasks.add("DEMO-1"))
	_, run := e.lease(t, tok)
	report := func(number int64, state string) proto.ReportReply {
		code, body := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, run.ID), fmt.Sprintf(`{"state":%q,"number":%d}`, state, number), tok))
		require.Equal(t, http.StatusOK, code, body)
		var out proto.ReportReply
		require.NoError(t, json.Unmarshal([]byte(body), &out))
		return out
	}
	require.Equal(t, int64(10), report(10, model.RunPreparing).Last)
	require.Equal(t, int64(11), report(11, model.RunRunning).Last)
	late := report(10, model.RunExited)
	require.Equal(t, int64(11), late.Last)
	require.Equal(t, model.RunRunning, late.State, "a late report changes nothing")
}
