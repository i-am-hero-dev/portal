package model

// Plan is what an account is allowed to use: the entitlements model of
// HERO-260. A Tier says which paid features an account bought; a Plan says
// how much of the platform it may consume (runners, tokens, daily LLM
// calls, request rates). They are separate on purpose: tiers are about
// price, plans are about capacity and abuse protection, and a demo account
// (HERO-259) needs hard caps no tier ever had.
type Plan string

// Plan constants.
const (
	// PlanOwner is unlimited. Every account that existed before plans were
	// introduced gets it (an empty plan on a subscription means owner), so
	// nothing an existing account does today can start failing.
	PlanOwner Plan = "owner"
	// PlanFree is the sane-caps plan for ordinary new accounts.
	PlanFree Plan = "free"
	// PlanDemo is the throw-away try-it account: no API tokens or MCP keys,
	// no runners, no webhooks, no push, small daily caps.
	PlanDemo Plan = "demo"
)

// Unlimited marks a numeric entitlement without a cap. It is -1, not 0,
// because 0 is a real value: a demo account may have zero runners.
const Unlimited = -1

// Entitlements is the full set of limits of one plan. Numeric fields use
// Unlimited (-1) for "no cap" and 0 for "none allowed".
type Entitlements struct {
	// CanAPITokens gates creating API tokens and MCP keys at all;
	// MaxAPITokens caps how many active ones there may be.
	CanAPITokens bool `json:"can_api_tokens"`
	MaxAPITokens int  `json:"max_api_tokens"`

	MaxRunners          int `json:"max_runners"`
	MaxAgentRunsPerDay  int `json:"max_agent_runs_per_day"`
	MaxProdChecksPerDay int `json:"max_prod_checks_per_day"`
	MaxLLMCallsPerDay   int `json:"max_llm_calls_per_day"`
	// MaxStorageMB caps the total size of a tenant's attachments and pages.
	MaxStorageMB int `json:"max_storage_mb"`
	MaxWebhooks  int `json:"max_webhooks"`

	Push bool `json:"push"`

	// Requests per minute per user (or token) on each surface.
	WebRPM int `json:"web_rpm"`
	APIRPM int `json:"api_rpm"`
	MCPRPM int `json:"mcp_rpm"`
	// RateByTier says /api and /mcp are limited by the user's RateTier, not
	// by APIRPM / MCPRPM (which stay 0 then). Only the demo plan keeps its own
	// numbers: a demo visitor is not a real user and has no level to raise.
	RateByTier bool `json:"rate_by_tier"`
}

var plans = map[Plan]Entitlements{
	PlanOwner: {
		CanAPITokens: true, MaxAPITokens: Unlimited,
		MaxRunners: Unlimited, MaxAgentRunsPerDay: Unlimited, MaxProdChecksPerDay: Unlimited,
		MaxLLMCallsPerDay: Unlimited, MaxStorageMB: Unlimited, MaxWebhooks: Unlimited,
		Push: true,
		// Web stays unlimited: the owner's browser must never be refused. API
		// and MCP are capped per token by the user's rate level, so a runaway
		// agent token is stopped while the browser keeps working.
		WebRPM: Unlimited, RateByTier: true,
	},
	PlanFree: {
		CanAPITokens: true, MaxAPITokens: 10,
		MaxRunners: 3, MaxAgentRunsPerDay: 20, MaxProdChecksPerDay: 20,
		MaxLLMCallsPerDay: 100, MaxStorageMB: 500, MaxWebhooks: 5,
		Push:   true,
		WebRPM: 300, RateByTier: true,
	},
	PlanDemo: {
		CanAPITokens: false, MaxAPITokens: 0,
		MaxRunners: 0, MaxAgentRunsPerDay: 0, MaxProdChecksPerDay: 3,
		MaxLLMCallsPerDay: 20, MaxStorageMB: 10, MaxWebhooks: 0,
		Push:   false,
		WebRPM: 120, APIRPM: 30, MCPRPM: 10,
	},
}

// IsValid reports whether p is a known plan.
func (p Plan) IsValid() bool {
	_, ok := plans[p]
	return ok
}

// Entitlements returns the limits of the plan. An empty plan is owner: the
// record predates plans, and those accounts must keep working. A non-empty
// plan this build does not know (a typo, a plan from a newer version, a
// tampered record) is free: unknown must never mean unlimited (HERO-265).
func (p Plan) Entitlements() Entitlements {
	if p == "" {
		return plans[PlanOwner]
	}
	if e, ok := plans[p]; ok {
		return e
	}
	return plans[PlanFree]
}
