package model

import "iamhero.dev/pkg/errx"

// RateTier is a user's level of request rate for API tokens and MCP. It is
// set per user by the owner (admin page) and replaces the plan's own request
// numbers for /api and /mcp: the plan keeps deciding features and quotas, the
// level decides how fast a token may call. The browser (web) rate is not
// part of it and stays with the plan.
type RateTier string

// Rate tiers.
const (
	// RateSimple is the default level of every new user.
	RateSimple RateTier = "simple"
	// RateAdvanced is for heavy agent use, given by the owner.
	RateAdvanced RateTier = "advanced"
)

// Requests per minute per token (actor) for each level.
const (
	simpleRPM   = 300
	advancedRPM = 1200
)

// RPM is the requests a minute one token may send to /api or /mcp. An empty
// or unknown tier counts as simple: unknown must never mean faster.
func (t RateTier) RPM() int {
	if t == RateAdvanced {
		return advancedRPM
	}
	return simpleRPM
}

// Normalize turns an empty or unknown stored value into RateSimple.
func (t RateTier) Normalize() RateTier {
	if t == RateAdvanced {
		return RateAdvanced
	}
	return RateSimple
}

// ParseRateTier checks input from a request: only the two known levels pass.
func ParseRateTier(s string) (RateTier, error) {
	switch t := RateTier(s); t {
	case RateSimple, RateAdvanced:
		return t, nil
	}
	return "", errx.Validation("rate level must be simple or advanced")
}
