package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPlan_Entitlements(t *testing.T) {
	tests := []struct {
		name string
		plan Plan
		want Entitlements
	}{
		{"owner is unlimited everywhere", PlanOwner, Entitlements{
			CanAPITokens: true, MaxAPITokens: Unlimited,
			MaxRunners: Unlimited, MaxAgentRunsPerDay: Unlimited, MaxProdChecksPerDay: Unlimited,
			MaxLLMCallsPerDay: Unlimited, MaxStorageMB: Unlimited, MaxWebhooks: Unlimited,
			Push: true, WebRPM: Unlimited, APIRPM: Unlimited, MCPRPM: Unlimited,
		}},
		{"free has sane caps", PlanFree, Entitlements{
			CanAPITokens: true, MaxAPITokens: 10,
			MaxRunners: 3, MaxAgentRunsPerDay: 20, MaxProdChecksPerDay: 20,
			MaxLLMCallsPerDay: 100, MaxStorageMB: 500, MaxWebhooks: 5,
			Push: true, WebRPM: 300, APIRPM: 120, MCPRPM: 120,
		}},
		{"demo has no tokens, runners, webhooks or push", PlanDemo, Entitlements{
			CanAPITokens: false, MaxAPITokens: 0,
			MaxRunners: 0, MaxAgentRunsPerDay: 0, MaxProdChecksPerDay: 3,
			MaxLLMCallsPerDay: 20, MaxStorageMB: 10, MaxWebhooks: 0,
			Push: false, WebRPM: 120, APIRPM: 30, MCPRPM: 10,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.plan.Entitlements())
		})
	}
}

// An account whose record has no plan (it predates plans) must keep today's
// freedom (owner); an unknown non-empty plan is free, never unlimited.
func TestPlan_Entitlements_EmptyIsOwnerUnknownIsFree(t *testing.T) {
	assert.Equal(t, PlanOwner.Entitlements(), Plan("").Entitlements())
	assert.Equal(t, PlanFree.Entitlements(), Plan("enterprise").Entitlements(), "unknown must not be unlimited")
}

func TestPlan_IsValid(t *testing.T) {
	assert.True(t, PlanOwner.IsValid())
	assert.True(t, PlanFree.IsValid())
	assert.True(t, PlanDemo.IsValid())
	assert.False(t, Plan("").IsValid(), "an empty plan is defaulted, not assignable")
	assert.False(t, Plan("enterprise").IsValid())
}
