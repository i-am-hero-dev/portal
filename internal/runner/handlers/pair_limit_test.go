package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// A full plan is named with the way out, and the code stays usable: after a
// revoke the same code is approved.
func TestPairing_FullPlanIsNamedAndTheCodeStaysUsable(t *testing.T) {
	e := newEnv(t)
	ents, err := entitlements.New(entitlements.Config{Plans: entitlements.StaticPlan(model.PlanFree), Counters: entitlements.NewMemoryCounters(), Logger: zap.NewNop()})
	require.NoError(t, err)
	ents.SetCounter(entitlements.ResourceRunners, e.svc.CountOfPerson)
	e.svc.SetEntitlements(ents)
	for range 3 {
		e.pairAs(t, "owner")
	}

	p := e.pair(t)
	body := e.decide(t, p.Code, true)
	require.Contains(t, body, "Machine limit reached: your free plan allows 3 runners")
	require.Contains(t, body, "Revoke a runner in Settings → Runners or change the plan")
	require.NotContains(t, body, "Could not check the code")
	require.NotContains(t, body, "remove one or upgrade")
	require.Contains(t, body, `value="`+p.Code+`"`, "the code stays in the field")

	rs, err := e.store.FindByTenant(ctxFor("owner"))
	require.NoError(t, err)
	status, _ := e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/revoke", nil, "owner"))
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, e.decide(t, p.Code, true), "Approved")
}
