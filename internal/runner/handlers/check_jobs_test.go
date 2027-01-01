package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/handlers"
	handlermocks "iamhero.dev/internal/runner/handlers/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/testtrain"
)

// A check job has paths of its own: a machine that asks for test jobs never sees one.
func TestRulesJobs_LeaseAndReport(t *testing.T) {
	jobs, tests := handlermocks.NewRulesJobs(t), handlermocks.NewTestJobs(t)
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) { h.SetRulesJobs(jobs); h.SetTestJobs(tests) }}
	t.Cleanup(func() { runSetup = nil })
	e, _ := runEnvWith(t, aliceApp(t), newLinkLog(t).store)
	tok := e.pairAs(t, "alice")

	job := &rulescheck.Job{ID: bson.NewObjectID(), Lease: 2, Repo: "acme/shop", Number: 3, Head: "h", Base: "b"}
	tests.EXPECT().Lease(mock.Anything, mock.Anything, 50*time.Millisecond).Return(nil, testtrain.ErrNoJob).Once()
	jobs.EXPECT().Lease(mock.Anything, mock.Anything, 50*time.Millisecond, mock.Anything).
		Run(func(ctx context.Context, rn *model.Runner, _ time.Duration, current rulescheck.Current) {
			again, err := current(ctx) // the same token, looked up again
			require.NoError(t, err)
			require.Equal(t, rn.ID, again.ID)
		}).Return(job, nil).Once()
	jobs.EXPECT().Lease(mock.Anything, mock.Anything, 50*time.Millisecond, mock.Anything).Return(nil, rulescheck.ErrNoJob).Once()
	report := &proto.RulesReport{Lease: 2, State: proto.RulesFindings, Findings: "rule: a.go"}
	jobs.EXPECT().Report(mock.Anything, mock.Anything, job.ID.Hex(), report).Return(nil).Once()
	jobs.EXPECT().Report(mock.Anything, mock.Anything, job.ID.Hex(), report).Return(rulescheck.ErrNotYours).Once()

	code, body := e.do(t, jsonReq(proto.PathTestLease, `{}`, tok))
	require.Equal(t, http.StatusNoContent, code, "only a check waits: %s", body)
	code, body = e.do(t, jsonReq(proto.PathRulesLease, `{}`, tok))
	require.Equal(t, http.StatusOK, code, body)
	var got proto.RulesJob
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	require.Equal(t, proto.RulesJob{ID: job.ID.Hex(), Lease: 2, Repo: "acme/shop", Number: 3, Head: "h", Base: "b", LimitSeconds: 600}, got)
	code, _ = e.do(t, jsonReq(proto.PathRulesLease, `{}`, tok))
	require.Equal(t, http.StatusNoContent, code)

	sent := `{"lease":2,"state":"findings","findings":"rule: a.go"}`
	for _, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathRulesReportFmt, job.ID.Hex()), sent, tok))
		require.Equal(t, want, code, body)
	}
}
