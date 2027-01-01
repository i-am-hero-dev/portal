package mcpserver

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// The longest brief of a caller beside that of iamhero is the one the texts for agents name.
func TestAgainBrief_TheLimitIsTheOneAgentsRead(t *testing.T) {
	_, err := os.Stat("../../plugin")
	noPlugin := os.IsNotExist(err) // the plugin is not part of the open-source tree
	var skill []byte
	if !noPlugin {
		skill, err = os.ReadFile("../../plugin/plugins/iamhero/skills/iamhero-work/SKILL.md")
		require.NoError(t, err)
	}
	guide, err := os.ReadFile("guide.md")
	require.NoError(t, err)
	change := &taskmodel.SpecChange{Back: &taskmodel.Comment{Review: &taskmodel.Review{}}}
	for _, limit := range []int{maxBrief, maxToldBrief} {
		most := limit - minSpecRoom - 2
		_, err = againBrief(strings.Repeat("x", most), change, limit)
		require.NoError(t, err)
		_, err = againBrief(strings.Repeat("x", most+1), change, limit)
		require.ErrorContains(t, err, strconv.Itoa(most))
		if !noPlugin {
			assert.Contains(t, string(skill), strconv.Itoa(most))
		}
		assert.Contains(t, string(guide), strconv.Itoa(most))
	}
}
