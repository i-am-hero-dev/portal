package mcpserver_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const listAll = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_tasks","arguments":{}}}`

// serverWithTasks answers a list with the same n rows each time.
func serverWithTasks(tb testing.TB, n int) *mcpserver.Server {
	tb.Helper()
	rows := make([]*taskmodel.Task, 0, n)
	for i := range n {
		rows = append(rows, &taskmodel.Task{
			ID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", i+1), Title: "The list of a large project answers in time, also when nobody asks for a part of it",
			Status: "done", Type: "bug", Priority: "medium", UpdatedAt: utc.Now(),
			Tags: []taskmodel.TagPair{{Key: "computer"}, {Key: "client", Value: "acme"}},
		})
	}
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	for _, row := range rows {
		row.ProjectID = p.ID
	}
	cfg := mcpserver.Config{Comments: taskmocks.NewCommentService(tb), Logger: zap.NewNop()}
	reader := mcpmocks.NewSummaryReader(tb)
	reader.EXPECT().ListSummaries(mock.Anything, mock.Anything).Return(rows, map[bson.ObjectID]string{}, nil)
	tasks := struct {
		*taskmocks.Service
		*mcpmocks.SummaryReader
	}{taskmocks.NewService(tb), reader}
	cfg.Tasks, cfg.Projects, cfg.BaseURL = tasks, mcpserver.Listing(tb, p), "https://hub.test"
	s, err := mcpserver.New(&cfg)
	require.NoError(tb, err)
	return s
}

// An answer is written once. Reading it back to check it against the schema
// cost over 200 allocations for each task of the list.
func TestListTasks_AnswerIsNotReadBack(t *testing.T) {
	const tasks = 500
	s := serverWithTasks(t, tasks)
	assert.Contains(t, mcpserver.Post(t, s, listAll), `"DEMO-500"`)
	perTask := testing.AllocsPerRun(5, func() { mcpserver.Post(t, s, listAll) }) / tasks
	assert.Less(t, perTask, 30.0, "allocations for one task of the list")
}

// What the answer for a whole project costs without the database:
// go test -run '^$' -bench ListTasks -benchmem ./internal/mcpserver/
func BenchmarkListTasks(b *testing.B) {
	s := serverWithTasks(b, 940)
	for b.Loop() {
		mcpserver.Post(b, s, listAll)
	}
}
