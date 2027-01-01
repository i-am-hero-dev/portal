package mcpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestCreatedFilter(t *testing.T) {
	noon := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	agent := &taskmodel.Task{CreatedAt: noon, CreatedBy: &taskmodel.Creator{ID: "tok#7-100-1", Type: "agent", Name: "Planner · session 7-100-1"}}
	owner := &taskmodel.Task{CreatedAt: noon, CreatedBy: &taskmodel.Creator{ID: "u1", Type: "user"}}
	old := &taskmodel.Task{CreatedAt: noon}
	mine := &eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "s1", MCPCallers: []string{"tok#7-100-1"}}}
	for _, c := range []struct {
		name              string
		f                 *createdFilter
		agent, owner, old bool
	}{
		{"no filter", nil, true, true, true},
		{"by an agent", &createdFilter{by: "agent"}, true, false, false},
		{"by a person", &createdFilter{by: "user"}, false, true, false},
		{"by a part of the name", &createdFilter{by: "planner"}, true, false, false},
		{"by a session", &createdFilter{by: "s1", session: mine}, true, false, false},
		{"not stored", &createdFilter{by: "unknown"}, false, false, true},
		{"after is inclusive", &createdFilter{after: noon}, true, true, true},
		{"before is exclusive", &createdFilter{before: noon}, false, false, false},
	} {
		assert.Equal(t, c.agent, c.f.has(agent), c.name)
		assert.Equal(t, c.owner, c.f.has(owner), c.name)
		assert.Equal(t, c.old, c.f.has(old), c.name)
	}
	_, err := timeField("since", "yesterday")
	require.ErrorContains(t, err, "since")
}

// Dependencies are followed through closed tasks and around a circle.
func TestPickTasks(t *testing.T) {
	a, b, c, d := &taskmodel.Task{Key: "DEMO-1"}, &taskmodel.Task{Key: "DEMO-2", Status: "done"}, &taskmodel.Task{Key: "DEMO-3"}, &taskmodel.Task{Key: "DEMO-4"}
	all := []*taskmodel.Task{a, b, c, d}
	for _, x := range all {
		x.ID = bson.NewObjectID()
	}
	a.DependsOn, b.DependsOn = []bson.ObjectID{b.ID, bson.NewObjectID()}, []bson.ObjectID{c.ID}
	c.DependsOn = []bson.ObjectID{a.ID}

	got, missing := pickTasks(all, []string{"demo-1", "https://iamhero.dev/t/DEMO-4", "NOPE-1"}, false)
	assert.Equal(t, []*taskmodel.Task{a, d}, got)
	assert.Equal(t, []string{"NOPE-1"}, missing)
	got, _ = pickTasks(all, []string{"DEMO-1"}, true)
	assert.Equal(t, []*taskmodel.Task{a, b, c}, got)
}
