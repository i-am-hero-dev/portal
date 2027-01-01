package mcpserver_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/page"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// readsLinkedOnce is one get_task of a subtask with n dependencies and n pages:
// a second read of any of them, or a read of one linked task alone, is not
// expected and fails.
func readsLinkedOnce(t *testing.T, n int) {
	r := newRig(t)
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Once()
	queries := taskmocks.NewSearchQueries(t)
	r.cfg.SearchQueries = queries
	parent := r.newTask("WORK-2", "parent")
	r.work.ParentTaskID = &parent.ID
	linked, want, listed := []*taskmodel.Task{parent}, []string{}, []*page.Page{}
	counts := map[bson.ObjectID]int{}
	for i := range n {
		dep := r.newTask(fmt.Sprintf("WORK-%d", 10+i), "dependency")
		r.work.DependsOn = append(r.work.DependsOn, dep.ID)
		linked, want = append(linked, dep), append(want, dep.Key)
		p := pageOf(r.work.ID, dep.Key)
		listed, counts[p.ID] = append(listed, p), 1
	}
	queries.EXPECT().Candidates(mock.Anything, mock.Anything).Return(nil, nil).Maybe() // related tasks
	queries.EXPECT().ByIDs(mock.Anything, append(append([]bson.ObjectID{}, r.work.DependsOn...), parent.ID)).Return(linked, nil).Once()
	pages := r.pageTools()
	pages.EXPECT().List(mock.Anything, r.work.ID).Return(listed, nil).Once()
	pages.EXPECT().CountPageAnswers(mock.Anything, listed).Return(counts, nil).Once()
	r.serve()

	var out mcpserver.TaskOut
	require.NoError(t, json.Unmarshal([]byte(r.must("get_task", map[string]any{"task_key": "WORK-1"})), &out))
	r.tasks.Service.AssertNumberOfCalls(t, "GetByKey", 1)
	assert.Equal(t, "WORK-2", out.Task.ParentKey)
	assert.Equal(t, want, out.Task.DependsOn)
	require.Len(t, out.Task.Pages, n)
	for _, p := range out.Task.Pages {
		assert.Equal(t, 1, p.Answers)
	}
}
