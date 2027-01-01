package mcpserver

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// The Stop hook of an orchestrator run has a copy of the list: it is a script of its own.
func TestOrchestratorTools_TheHookKnowsThem(t *testing.T) {
	const hook = "../runnercli/lost_call.mjs"
	testfiles.Reads(t, hook)
	raw, err := os.ReadFile(hook)
	require.NoError(t, err)
	list := regexp.MustCompile(`(?s)const tools = \[(.*?)\];`).FindSubmatch(raw)
	require.NotNil(t, list)
	var known []string
	for _, m := range regexp.MustCompile(`"([a-z_]+)"`).FindAllSubmatch(list[1], -1) {
		known = append(known, string(m[1]))
	}
	require.Equal(t, slices.Sorted(maps.Keys(orchestratorTools)), known, "the list of tools in internal/runnercli/lost_call.mjs")
}
