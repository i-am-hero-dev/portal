package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// HERO-286: a template secret the hub sent no value for fails the run
// before anything starts, naming it; values already opened for a recipe
// are reused, and the agent gets the template's names sorted, once.
func TestTemplateSecrets(t *testing.T) {
	r := &proto.Run{AgentSecrets: []string{"JIRA_TOKEN"}}
	_, err := withTemplateSecrets(r, nil)
	require.ErrorContains(t, err, "missing run secret JIRA_TOKEN")

	vals, err := withTemplateSecrets(r, map[string]string{"JIRA_TOKEN": "x", "DB": "y"})
	require.NoError(t, err)
	r.AgentSecrets = []string{"JIRA_TOKEN", "DB", "JIRA_TOKEN"}
	assert.Equal(t, []string{"DB=y", "JIRA_TOKEN=x"}, templateSecretEnv(r, vals))

	vals, err = withTemplateSecrets(&proto.Run{}, nil)
	require.NoError(t, err)
	assert.Nil(t, vals)
}
