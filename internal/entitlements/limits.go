package entitlements

import "iamhero.dev/internal/billing/model"

// resourceLimit maps a Resource to its cap and the plural noun used in
// refusal messages.
func resourceLimit(e model.Entitlements, r Resource) (limit int, noun string) {
	switch r {
	case ResourceAPITokens:
		return e.MaxAPITokens, "API tokens"
	case ResourceRunners:
		return e.MaxRunners, "runners"
	case ResourceWebhooks:
		return e.MaxWebhooks, "webhooks"
	}
	return model.Unlimited, string(r)
}

// quotaLimit maps a Quota to its daily cap and noun.
func quotaLimit(e model.Entitlements, q Quota) (limit int, noun string) {
	switch q {
	case QuotaAgentRuns:
		return e.MaxAgentRunsPerDay, "agent runs"
	case QuotaProdChecks:
		return e.MaxProdChecksPerDay, "production checks"
	case QuotaLLMCalls:
		return e.MaxLLMCallsPerDay, "AI calls"
	}
	return model.Unlimited, string(q)
}
