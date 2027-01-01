package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/utc"
)

// get_task returns agent_activity only once a session is known for the task, with
// the MCP prefix cut off the tool name.
func TestMCP_GetTaskAgentActivity(t *testing.T) {
	r := newRig(t)
	r.noComments()
	liveness := eventmocks.NewLivenessReader(t)
	r.cfg.Liveness = liveness
	ids := []bson.ObjectID{r.work.ID}
	liveness.EXPECT().LivenessFor(mock.Anything, ids).Return(nil, nil).Once()
	r.serve()
	args := map[string]any{"task_key": "WORK-1"}

	assert.NotContains(t, r.must("get_task", args), "agent_activity", "never claimed by a hooked session")
	liveness.EXPECT().LivenessFor(mock.Anything, ids).Return(map[bson.ObjectID]eventmodel.Liveness{r.work.ID: {
		State: "active", LastEventAt: utc.Now().Add(-2 * time.Minute), LastTool: "mcp__iamhero__claim_task", Machine: "Studio", Sessions: 1,
	}}, nil).Once()
	text := r.must("get_task", args)
	for _, want := range []string{`"agent_activity"`, `"state":"active"`, `"last_tool":"claim_task"`, `"machine":"Studio"`, `"sessions":1`} {
		assert.Contains(t, text, want)
	}
}

// Task answers carry the web page of the task, so an agent can give a person a link.
func TestMCP_TaskResponsesHaveWebURL(t *testing.T) {
	r := newRig(t)
	r.noComments()
	r.updates(r.work, anyUpdate, nil)
	r.tasks.Service.EXPECT().List(mock.Anything, r.project.ID.Hex()).Return(tasksOf(r.work), nil).Once()
	r.serve()
	want := `"url":"http://hub.test/t/WORK-1"`
	for _, tool := range []string{"get_task", "update_task"} {
		assert.Contains(t, r.must(tool, map[string]any{"task_key": "WORK-1"}), want, tool)
	}
	assert.Contains(t, r.must("list_tasks", map[string]any{}), want)
}
