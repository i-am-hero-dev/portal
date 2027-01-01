package views

import (
	"fmt"
	"slices"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// LimitRow is one line of the "Plan & limits" panel.
type LimitRow struct {
	Label string
	// Value is the text shown: "2 of 3", "4 · unlimited", "not included".
	Value string
	// Full marks a row at or over its cap, so it can be shown as a warning.
	Full bool
	// Muted dims a "not included" value so a plan with many of them stays
	// readable instead of a wall of negatives in the same ink as real numbers.
	Muted bool
	// Tenant marks what the members of a shared tenant share: its limit is of
	// the tenant's plan, not of the person's own.
	Tenant bool
}

// shared reports whether the page is of a shared tenant, where two plans apply.
func shared(u *entitlements.Usage) bool { return u != nil && u.OwnPlan != "" }

// TenantRows are the rows on the tenant's plan.
func TenantRows(u *entitlements.Usage) []LimitRow { return rowsOf(u, true) }

// OwnRows are the rows on the person's own plan.
func OwnRows(u *entitlements.Usage) []LimitRow { return rowsOf(u, false) }

func rowsOf(u *entitlements.Usage, tenant bool) []LimitRow {
	return slices.DeleteFunc(PlanRows(u), func(r LimitRow) bool { return r.Tenant != tenant })
}

// notIncluded is the value of a capability the plan does not have.
const notIncluded = "not included"

// capText formats a count against a cap. -1 is unlimited, 0 is not
// included on the plan.
func capText(used int64, max int, unit string) (text string, full bool) {
	switch max {
	case model.Unlimited:
		return fmt.Sprintf("%d%s · unlimited", used, unit), false
	case 0:
		return notIncluded, false
	}
	return fmt.Sprintf("%d of %d%s", used, max, unit), used >= int64(max)
}

// rateText formats a requests-per-minute limit.
func rateText(rpm int) string {
	if rpm == model.Unlimited {
		return "unlimited"
	}
	return fmt.Sprintf("%d / min", rpm)
}

func flagText(on bool) string {
	if on {
		return "included"
	}
	return notIncluded
}

// PlanRows turns the usage into the rows the panel prints. It lives in Go,
// not in the template, so the formatting is covered by a plain test.
func PlanRows(u *entitlements.Usage) []LimitRow {
	e := u.Entitlements
	row := func(label string, used int64, max int, unit string) LimitRow {
		t, full := capText(used, max, unit)
		return LimitRow{Label: label, Value: t, Full: full, Muted: t == notIncluded}
	}
	tokens := row("API tokens", u.APITokens, e.MaxAPITokens, "")
	if !e.CanAPITokens {
		tokens = LimitRow{Label: "API tokens", Value: notIncluded, Muted: true}
	}
	apiRate, mcpRate := rateText(e.APIRPM), rateText(e.MCPRPM)
	if e.RateByTier {
		// The level, not the plan, sets the machine rate: say which level and
		// what it allows per token.
		apiRate = fmt.Sprintf("%d / min per token · %s level", u.RateTier.RPM(), u.RateTier.Normalize())
		mcpRate = apiRate
	}
	ofTenant := func(r LimitRow) LimitRow {
		r.Tenant = true
		return r
	}
	return []LimitRow{
		tokens,
		row("runners", u.Runners, e.MaxRunners, ""),
		row("agent runs today", u.AgentRunsToday, e.MaxAgentRunsPerDay, ""),
		ofTenant(row("prod checks today", u.ProdChecksToday, e.MaxProdChecksPerDay, "")),
		row("AI calls today", u.LLMCallsToday, e.MaxLLMCallsPerDay, ""),
		ofTenant(row("files and pages", u.StorageMB, e.MaxStorageMB, " MB")),
		ofTenant(row("webhooks", u.Webhooks, e.MaxWebhooks, "")),
		{Label: "push notifications", Value: flagText(e.Push), Muted: !e.Push},
		{Label: "requests: web", Value: rateText(e.WebRPM)},
		{Label: "requests: API", Value: apiRate},
		{Label: "requests: MCP", Value: mcpRate},
	}
}
