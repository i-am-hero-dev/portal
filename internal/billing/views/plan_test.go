package views_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	assert.Equal(t, "120 of 500 MB", r["files and pages"].Value)
	assert.Equal(t, "2 of 10", r["API tokens"].Value)
	assert.Equal(t, "300 / min", r["requests: web"].Value)
}

func TestPlanRows_OwnerIsUnlimited(t *testing.T) {
	u := &entitlements.Usage{Plan: model.PlanOwner, Entitlements: model.PlanOwner.Entitlements(), Runners: 7}
	r := rows(u)
	assert.Equal(t, "7 · unlimited", r["runners"].Value)
	assert.False(t, r["runners"].Full)
	assert.Equal(t, "unlimited", r["requests: web"].Value)
	assert.Equal(t, "300 / min per token · simple level", r["requests: MCP"].Value, "machine traffic follows the user's level, simple when empty")
	assert.Equal(t, "300 / min per token · simple level", r["requests: API"].Value)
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

func TestPlanRows_MachineRateFollowsTheLevel(t *testing.T) {
	tests := []struct {
		name string
		plan model.Plan
		tier model.RateTier
		want string
	}{
		{"owner plan, advanced", model.PlanOwner, model.RateAdvanced, "1200 / min per token · advanced level"},
		{"free plan, simple", model.PlanFree, model.RateSimple, "300 / min per token · simple level"},
		{"free plan, unknown level reads as simple", model.PlanFree, "turbo", "300 / min per token · simple level"},
		{"demo keeps its own numbers", model.PlanDemo, model.RateAdvanced, "10 / min"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := rows(&entitlements.Usage{Plan: tt.plan, Entitlements: tt.plan.Entitlements(), RateTier: tt.tier})
			assert.Equal(t, tt.want, r["requests: MCP"].Value)
		})
	}
}

// In a shared tenant every row is in exactly one of the two panels, under the
// plan that limits it.
func TestSubscriptionPage_SharedTenantHasAPanelPerPlan(t *testing.T) {
	u := &entitlements.Usage{Plan: model.PlanOwner, OwnPlan: model.PlanFree, Entitlements: model.PlanFree.Entitlements()}
	labels := func(rows []views.LimitRow) (out []string) {
		for _, r := range rows {
			out = append(out, r.Label)
		}
		return out
	}
	assert.Equal(t, []string{"prod checks today", "files and pages", "webhooks"}, labels(views.TenantRows(u)))
	assert.Len(t, views.OwnRows(u), len(views.PlanRows(u))-3)

	page := func(u *entitlements.Usage) string {
		var b strings.Builder
		require.NoError(t, views.SubscriptionPage(views.SubscriptionPageData{Usage: u}).Render(context.Background(), &b))
		return b.String()
	}
	html := page(u)
	assert.Contains(t, html, "This tenant: plan &amp; limits")
	assert.Contains(t, html, "Yours: plan &amp; limits")
	assert.NotContains(t, html, "in all tenants")
	u.Tenants = 2
	assert.Contains(t, page(u), "counted in all tenants of that owner together")
	u.OwnPlan = ""
	html = page(u)
	assert.Contains(t, html, "counted in all tenants you own together")
	u.Tenants = 1
	html = page(u)
	assert.NotContains(t, html, "in all tenants")
	assert.NotContains(t, html, "Yours: plan")
	assert.NotContains(t, html, "This tenant: plan")
}
