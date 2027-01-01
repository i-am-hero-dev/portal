package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTier_IsValid(t *testing.T) {
	tests := []struct {
		name  string
		tier  Tier
		valid bool
	}{
		{"free tier is valid", TierFree, true},
		{"pro tier is valid", TierPro, true},
		{"team tier is valid", TierTeam, true},
		{"unknown tier is invalid", Tier("enterprise"), false},
		{"empty string is invalid", Tier(""), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, tt.tier.IsValid())
		})
	}
}

func TestTier_Limits(t *testing.T) {
	tests := []struct {
		name     string
		tier     Tier
		expected TierLimits
	}{
		{
			name: "free tier has unlimited projects and no advanced features",
			tier: TierFree,
			expected: TierLimits{
				MaxProjects:        0,
				AutonomousPlanning: false,
				FullKnowledgeGraph: false,
			},
		},
		{
			name: "pro tier has unlimited projects and all advanced features",
			tier: TierPro,
			expected: TierLimits{
				MaxProjects:        0,
				AutonomousPlanning: true,
				FullKnowledgeGraph: true,
			},
		},
		{
			name: "team tier has unlimited projects and all advanced features",
			tier: TierTeam,
			expected: TierLimits{
				MaxProjects:        0,
				AutonomousPlanning: true,
				FullKnowledgeGraph: true,
			},
		},
		{
			name:     "invalid tier returns zero value limits",
			tier:     Tier("unknown"),
			expected: TierLimits{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.tier.Limits())
		})
	}
}
