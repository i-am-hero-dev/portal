package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	orchservice "iamhero.dev/internal/orchestrator/service"
)

// The log of an orchestrator run leaves out what these tools answer, so each of
// them must be one of its tools and marked as reading here too.
func TestOrchestratorTools_TheLogKnowsWhichRead(t *testing.T) {
	for tool := range orchservice.ReadingTools {
		assert.Contains(t, orchestratorTools, tool)
	}
}
