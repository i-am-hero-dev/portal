package views_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/billing/views"
	"iamhero.dev/internal/entitlements"
)

func rows(u *entitlements.Usage) map[string]views.LimitRow {
	out := map[string]views.LimitRow{}
	for _, r := range views.PlanRows(u) {
		out[r.Label] = r
	}
	return out
}

func TestPlanRows_FreeShowsUsageAgainstCaps(t *testing.T) {
	u := &entitlements.Usage{
		Plan: model.PlanFree, Entitlements: model.PlanFree.Entitlements(),
		Runners: 3, AgentRunsToday: 4, StorageMB: 120, APITokens: 2,
	}
	r := rows(u)
	assert.Equal(t, "3 of 3", r["runners"].Value)
	assert.True(t, r["runners"].Full, "at the cap is flagged")
	assert.Equal(t, "4 of 20", r["agent runs today"].Value)
	assert.False(t, r["agent runs today"].Full)
	assert.Equal(t, "120 of 500 MB", r["attachments"].Value)
	assert.Equal(t, "2 of 10", r["API tokens"].Value)
	assert.Equal(t, "300 / min", r["requests: web"].Value)
}

func TestPlanRows_OwnerIsUnlimited(t *testing.T) {
	u := &entitlements.Usage{Plan: model.PlanOwner, Entitlements: model.PlanOwner.Entitlements(), Runners: 7}
	r := rows(u)
	assert.Equal(t, "7 · unlimited", r["runners"].Value)
	assert.False(t, r["runners"].Full)
	assert.Equal(t, "unlimited", r["requests: MCP"].Value)
	assert.Equal(t, "included", r["push notifications"].Value)
}

func TestPlanRows_DemoShowsWhatIsNotIncluded(t *testing.T) {
	u := &entitlements.Usage{Plan: model.PlanDemo, Entitlements: model.PlanDemo.Entitlements()}
	r := rows(u)
	for _, label := range []string{"API tokens", "runners", "webhooks", "push notifications", "agent runs today"} {
		assert.Equal(t, "not included", r[label].Value, label)
		assert.False(t, r[label].Full, label)
	}
	assert.Equal(t, "0 of 3", r["prod checks today"].Value)
}
