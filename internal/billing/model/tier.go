// Package model provides billing domain data structures.
package model

// Tier represents a subscription tier.
type Tier string

// Tier constants.
const (
	TierFree = Tier("free")
	TierPro  = Tier("pro")
	TierTeam = Tier("team")
)

// TierLimits defines the limits for a subscription tier.
type TierLimits struct {
	MaxProjects        int  `json:"maxProjects"`
	AutonomousPlanning bool `json:"autonomousPlanning"`
	FullKnowledgeGraph bool `json:"fullKnowledgeGraph"`
}

// Free has no project cap: since the GTD pivot iamhero is a personal
// tracker, and a person keeps many projects (GTD treats any multi-step
// outcome as one). The cap was from the old per-project pricing.
var tierLimits = map[Tier]TierLimits{
	TierFree: {MaxProjects: 0, AutonomousPlanning: false, FullKnowledgeGraph: false},
	TierPro:  {MaxProjects: 0, AutonomousPlanning: true, FullKnowledgeGraph: true},
	TierTeam: {MaxProjects: 0, AutonomousPlanning: true, FullKnowledgeGraph: true},
}

// IsValid returns true if the tier is a known tier.
func (t Tier) IsValid() bool {
	_, ok := tierLimits[t]
	return ok
}

// Limits returns the TierLimits for the tier.
func (t Tier) Limits() TierLimits {
	return tierLimits[t]
}
