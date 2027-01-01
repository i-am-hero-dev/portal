package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/dockertool"
)

// A runner's hello reads the tasks of its folders and their pull requests once
// each, however many folders it names.
func TestHello_FiveAnd150FoldersReadOnceEach(t *testing.T) {
	folders := make([]runnermodel.FolderStatus, 150)
	tasks := map[string]*taskmodel.Task{}
	for i := range folders {
		key := fmt.Sprintf("DEMO-%d", i+1)
		tasks[key] = &taskmodel.Task{ID: bson.NewObjectID(), Key: key, Status: taskmodel.StatusDone}
		ref := key
		if i == 0 {
			ref = tasks[key].ID.Hex()
		}
		if i == 1 {
			ref = "/t/" + key
		}
		folders[i] = runnermodel.FolderStatus{TaskKey: ref, Path: "/runner/" + key}
	}

	for _, count := range []int{5, 150} {
		machine := &runnermodel.Runner{TenantID: "alice"}
		runners := runnermocks.NewService(t)
		runners.EXPECT().Authenticate(mock.Anything, "test").Return(machine, nil)
		runners.EXPECT().Hello(mock.Anything, machine, mock.MatchedBy(func(st *runnermodel.Status) bool { return len(st.Folders) == count })).Return(nil)
		runners.EXPECT().TakeRemove(mock.Anything, machine).Return(nil, nil)
		search := taskmocks.NewSearchStorage(t)
		search.EXPECT().FindTaskStates(inTenant("alice"), mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, keys []string, ids []bson.ObjectID) (found []*taskmodel.Task, err error) {
				assert.Equal(t, count, len(keys)+len(ids))
				for _, key := range keys {
					found = append(found, tasks[key])
				}
				assert.Equal(t, []bson.ObjectID{tasks["DEMO-1"].ID}, ids)
				for i, key := range keys {
					assert.Equal(t, fmt.Sprintf("DEMO-%d", i+2), key)
				}
				return append(found, tasks["DEMO-1"]), nil
			}).Once()
		store := deliverymocks.NewStorage(t)
		store.EXPECT().ByTasks(inTenant("alice"), mock.Anything).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) (out []deliverymodel.Delivery, err error) {
			assert.Len(t, ids, count)
			for i := range count {
				assert.Contains(t, ids, tasks[fmt.Sprintf("DEMO-%d", i+1)].ID)
			}
			for _, id := range ids {
				record := deliverymodel.Delivery{TaskID: id}
				record.SetPR(&deliverymodel.PR{Repo: "o/r", Number: 1, State: deliverymodel.PRMerged, HeadSHA: "a1", MergeSHA: "b1"})
				out = append(out, record)
			}
			return out, nil
		}).Once()

		app := fiber.New()
		h := runnerhandlers.New(runners, "", zap.NewNop())
		h.SetTaskKeys(tasksvc.NewSearchQueryService(search))
		h.SetTaskPRStates(taskPRs{deliveries(t, store)})
		h.RegisterPublicRoutes(app)

		data, err := json.Marshal(runnermodel.Status{Folders: folders[:count]})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, proto.APIPrefix+"hello", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var result proto.HelloResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
		require.NoError(t, resp.Body.Close())
		require.Len(t, result.Closed, count)
		require.Empty(t, result.PRs)
		require.Len(t, result.Merged, count)
		require.Equal(t, "a1", result.Merged[folders[0].TaskKey][0].Head)
		require.Equal(t, "done", result.Closed[folders[1].TaskKey])
	}
}
