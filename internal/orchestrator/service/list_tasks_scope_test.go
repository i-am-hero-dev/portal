package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
)

// unscopedListTasks are the lines of text that name list_tasks, quoted or not, without the project.
func unscopedListTasks(text string) []string {
	var bad []string
	for line := range strings.Lines(text) {
		plain := strings.ReplaceAll(line, "`", "")
		if strings.Count(plain, "list_tasks") != strings.Count(plain, "list_tasks with project_key") {
			bad = append(bad, strings.TrimSpace(line))
		}
	}
	return bad
}

// A run's token is refused a list_tasks that names no project.
func TestRules_EveryListTasksNamesTheProject(t *testing.T) {
	require.Contains(t, rules, "list_tasks")
	assert.Empty(t, unscopedListTasks(rules))
	assert.Equal(t, []string{"Read list_tasks with status hold."},
		unscopedListTasks("Only `list_tasks` with `project_key` lists them.\nRead list_tasks with status hold.\n"))
}

// The queue that the prompt cannot show whole is read with the project too.
func TestNobodyHas_TheFallbacksNameTheProject(t *testing.T) {
	long := &orchestrator.Moves{NobodyRead: true}
	for range 100 {
		long.Nobody = append(long.Nobody, orchestrator.Unassigned{TaskKey: "DEMO-1000", Priority: "critical"})
	}
	for name, mv := range map[string]*orchestrator.Moves{"unread": {}, "too long": long} {
		said := nobodyHas("DEMO", mv)
		assert.Contains(t, said, "`list_tasks` with `project_key` DEMO", name)
		assert.Empty(t, unscopedListTasks(said), name)
	}
}
