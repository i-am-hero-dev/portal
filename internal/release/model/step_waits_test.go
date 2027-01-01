package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Only a macOS runner that is due waits for a person: every other step that is not ok failed.
func TestStep_WaitsForPerson(t *testing.T) {
	for _, tc := range []struct {
		name, conclusion string
		waits            bool
	}{
		{StepMacosRunner, "action_required", true},
		{StepMacosRunner, "failure", false},
		{StepMacosRunner, "cancelled", false},
		{StepDeploy, "failure", false},
		{StepDeploy, "action_required", false},
		{StepDeployCheck, "cancelled", false},
		{"publish", "action_required", false},
	} {
		st := &Step{Name: tc.name, Conclusion: tc.conclusion}
		assert.Equal(t, tc.waits, st.WaitsForPerson(), "%s %s", tc.name, tc.conclusion)
	}
}
