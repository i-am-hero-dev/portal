package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/reaction"
	runmocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// lastPlace refuses: another start took the last run of the day. taken happens before.
func lastPlace(t *testing.T, taken func()) *svcmocks.RunAllowance {
	t.Helper()
	m := svcmocks.NewRunAllowance(t)
	m.EXPECT().Reserve(mock.Anything, entitlements.QuotaAgentRuns).RunAndReturn(func(context.Context, entitlements.Quota) (func(context.Context), error) {
		taken()
		return nil, errx.Forbidden("no agent runs are left today")
	})
	return m
}

// A refusal never says that the run is over: that would end the round of the other start.
func TestQAWalks_TheLastPlaceWasTaken(t *testing.T) {
	now := utc.Now()
	st := newRunDesk(t)
	machines := runmocks.NewStorage(t)
	machines.EXPECT().FindActive(mock.Anything).Return([]*model.Runner{{ID: bson.NewObjectID(), LastSeenAt: &now, Status: model.Status{Pipelines: []string{model.QAPipeline}}}}, nil)
	r := &qamodel.Round{TenantID: "alice", OwnerID: "alice", RunID: bson.NewObjectID(), EpicKey: "DEMO-1"}
	s := &QAWalks{Runs: st.store, Machines: machines, Workflows: quietWorkflows(t), Now: utc.Now}
	ctx := tenant.Set(t.Context(), "alice")

	s.Plan = lastPlace(t, func() {})
	why, err := s.Walk(ctx, r)
	var later *reaction.NotNow
	require.ErrorAs(t, err, &later)
	assert.Empty(t, why)

	s.Plan = lastPlace(t, func() { st.run = &model.Run{ID: r.RunID, State: model.RunQueued} })
	why, err = s.Walk(ctx, r)
	require.NoError(t, err, "the other start queued it")
	assert.Empty(t, why)
}
