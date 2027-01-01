package mcpserver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func tasksOf(t ...*taskmodel.Task) []*taskmodel.Task { return t }

func anyUpdate(*task.UpdateInput) bool { return true }

// get_task with comments:true returns the comments newest first without a claim,
// honours comments_limit, refuses a bad limit or filter, and never opens a task
// outside the token's area.
func TestMCP_GetTaskComments(t *testing.T) {
	r := newRig(t)
	r.hasNot("DEMO-1")
	said := func(minutes int, body string) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentReview, AuthorType: "agent", AuthorName: "work agent", Body: body, CreatedAt: utc.Now().Add(time.Duration(minutes) * time.Minute)}
	}
	stored := []*taskmodel.Comment{said(-2, "first note"), said(-1, "plan review")}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(stored, nil)
	r.comments.CommentService.EXPECT().CreateTyped(mock.Anything, r.work.ID.Hex(), "plan review", "review").Return(stored[1], nil).Once()
	r.serve()
	get := func(more map[string]any) map[string]any {
		more["task_key"] = "WORK-1"
		return more
	}

	r.must("comment_task", map[string]any{"task_key": "WORK-1", "body": "plan review", "type": "review"})
	assert.NotContains(t, r.must("get_task", get(map[string]any{})), "plan review", "comments are off by default")

	text := r.must("get_task", get(map[string]any{"comments": true}))
	assert.Contains(t, text, `"type":"review"`)
	assert.Contains(t, text, `"by":"work agent"`)
	newest, oldest := strings.Index(text, "plan review"), strings.Index(text, "first note")
	require.True(t, newest >= 0 && oldest >= 0, text)
	assert.Less(t, newest, oldest, "newest first")

	text = r.must("get_task", get(map[string]any{"comments": true, "comments_limit": 1}))
	assert.Contains(t, text, "plan review")
	assert.NotContains(t, text, "first note")
	assert.Contains(t, text, `"comments_older":1`)

	assert.Contains(t, r.refused("get_task", get(map[string]any{"comments": true, "comments_limit": 101})), "comments_limit")
	for _, bad := range []map[string]any{{"comments_before": "nothing"}, {"comments_by": "agents"}} {
		bad["comments"] = true
		r.refused("get_task", get(bad))
	}
	r.refused("get_task", map[string]any{"task_key": "DEMO-1", "comments": true})
}
