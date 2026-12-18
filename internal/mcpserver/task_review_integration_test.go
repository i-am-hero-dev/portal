//go:build integration

package mcpserver_test

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectstorage "iamhero.dev/internal/project/storage"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/utc"
)

// An agent's new task in a project with a PRD cannot be claimed until its
// review ends; a task the agent says the owner asked for can, at once.
func TestMCP_AgentTaskIsLockedUntilReviewed(t *testing.T) {
	f := setup(t)
	svc, ok := f.tasks.(*tasksvc.TaskService)
	require.True(t, ok)
	svc.SetReviewGate(true)

	pid, err := bson.ObjectIDFromHex(f.workProjectID)
	require.NoError(t, err)
	ps := projectstorage.NewMongoStorage(f.ses, zap.NewNop())
	p, err := ps.FindByID(f.owner, pid)
	require.NoError(t, err)
	now := utc.Now()
	p.PRD, p.PRDUpdatedAt = "We build a video tool for solo creators.", &now
	require.NoError(t, projectstorage.NewPRDMongoStorage(f.ses).SetPRD(f.owner, p, nil))

	text, isErr := f.call(t, "create_task", map[string]any{"project_key": f.workProjectKey, "title": "Render intro"})
	require.False(t, isErr, text)
	key := keyIn(t, text)
	text, isErr = f.call(t, "claim_task", map[string]any{"task_key": key})
	require.True(t, isErr, text)
	assert.Contains(t, text, "awaiting review")

	text, isErr = f.call(t, "get_task", map[string]any{"task_key": key})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"prd_review"`)
	assert.Contains(t, text, `"state":"pending"`)
	assert.Contains(t, text, `"awaiting":true`)

	// The agent cannot get round the lock with update_task either.
	text, isErr = f.call(t, "update_task", map[string]any{"task_key": key, "status": "in_progress"})
	require.True(t, isErr, text)
	assert.Contains(t, text, "awaiting review")
	text, isErr = f.call(t, "get_task", map[string]any{"task_key": key})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"todo"`)

	// A made-up quote of the owner does not skip the review: the task is
	// locked just the same, and the quote is kept as the agent's claim.
	text, isErr = f.call(t, "create_task", map[string]any{"project_key": f.workProjectKey, "title": "Cut the render step", "owner_asked": "the owner told me to cut the render step today"})
	require.False(t, isErr, text)
	quoted := keyIn(t, text)
	text, isErr = f.call(t, "claim_task", map[string]any{"task_key": quoted})
	require.True(t, isErr, text)
	assert.Contains(t, text, "awaiting review")
	text, isErr = f.call(t, "update_task", map[string]any{"task_key": quoted, "status": "in_progress"})
	require.True(t, isErr, text)
	text, isErr = f.call(t, "get_task", map[string]any{"task_key": quoted})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"state":"pending"`)
	assert.Contains(t, text, "the owner told me to cut the render step today")
}

// keyIn is the task key in a tool's JSON answer.
func keyIn(t *testing.T, text string) string {
	t.Helper()
	m := regexp.MustCompile(`"key":\s*"([A-Z]+-[0-9]+)"`).FindStringSubmatch(text)
	require.Len(t, m, 2, text)
	return m[1]
}
