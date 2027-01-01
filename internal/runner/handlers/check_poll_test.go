package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/mocks"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// A token revoked while the request waits, or while it claims, ends it without a job.
func TestRulesJobs_RevokedDuringThePoll(t *testing.T) {
	for name, claimed := range map[string]bool{"between two looks": false, "inside a claim": true} {
		t.Run(name, func(t *testing.T) { revokedDuringThePoll(t, claimed) })
	}
}

func revokedDuringThePoll(t *testing.T, claimed bool) {
	queue := mocks.NewQueue(t)
	var e *env
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		h.SetRulesJobs(&rulescheck.Service{Jobs: queue, Every: time.Millisecond})
		h.SetLeaseWait(time.Minute)
	}}
	t.Cleanup(func() { runSetup = nil })
	e, _ = runEnvWith(t, aliceApp(t), newLinkLog(t).store)
	tok := e.pairAs(t, "alice")
	status := `{"testJobs":true,"checkouts":[{"repo":"acme/shop","folder":"/src/shop"}],"protocol":1}`
	code, body := e.do(t, jsonReq(proto.PathHello, status, tok))
	require.Less(t, code, http.StatusMultipleChoices, body)

	var job *rulescheck.Job
	found := error(rulescheck.ErrNoJob)
	if claimed {
		job, found = &rulescheck.Job{Repo: "acme/shop"}, nil
		queue.EXPECT().Untake(mock.Anything, job).Return(nil).Once()
	}
	queue.EXPECT().Take(mock.Anything, mock.Anything, []string{"acme/shop"}, mock.Anything).
		Run(func(_ context.Context, rn *model.Runner, _ []string, _ time.Time) {
			require.NoError(t, e.store.Revoke(ctxFor("alice"), rn.ID, utc.Now()))
		}).Return(job, found).Once()
	code, body = e.do(t, jsonReq(proto.PathRulesLease, `{}`, tok))
	require.Equal(t, http.StatusUnauthorized, code, body)
}
