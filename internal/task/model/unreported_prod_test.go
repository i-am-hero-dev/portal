package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A @prod scenario is checked on production, so a hand-over does not wait for the agent
// to answer it.
func TestUnreportedScenarios_NotTheProdOnes(t *testing.T) {
	tk := &Task{Scenarios: []Scenario{{ID: "S1", Tag: "manual"}, {ID: "S2", Tag: "prod"}}}
	assert.Equal(t, []string{"S1"}, tk.UnreportedScenarios())
}
