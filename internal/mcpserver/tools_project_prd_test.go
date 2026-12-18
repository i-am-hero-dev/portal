package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
)

// Agents read the PRD through get_project.
func TestProjectDetail_CarriesPRD(t *testing.T) {
	at := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	d := projectDetail(&projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", PRD: "## Why it exists\ncomics", PRDUpdatedAt: &at})
	assert.Equal(t, "## Why it exists\ncomics", d.PRD)
	assert.Equal(t, "2026-12-13T09:00:00Z", d.PRDUpdatedAt)

	empty := projectDetail(&projectmodel.Project{ID: bson.NewObjectID(), Key: "X"})
	assert.Empty(t, empty.PRD)
	assert.Empty(t, empty.PRDUpdatedAt)
}

// Agents cannot change the PRD: update_project has no prd field and its
// input schema refuses unknown fields, so the call fails before any write.
func TestUpdateProject_RefusesPRD(t *testing.T) {
	srv, err := New(&Config{
		Tasks: stubTasks{}, LinkQueries: stubLinks{}, Comments: stubComments{}, Projects: stubProjects{}, Merger: stubMerger{},
		Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "update_project",
		Arguments: map[string]any{"project_key": "DEMO", "prd": "agent's own goal"},
	})
	msg := ""
	if err != nil {
		msg = err.Error()
	} else {
		require.True(t, res.IsError, "update_project with prd must be refused")
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				msg += tc.Text
			}
		}
	}
	// The refusal must come from the schema (unknown field), not from a
	// later step such as "project not found".
	assert.Contains(t, msg, "prd")
}
