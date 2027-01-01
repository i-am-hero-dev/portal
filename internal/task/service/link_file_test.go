package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

const (
	fileURL = "https://github.com/acme/app/blob/0123456/a.svg"
	fileKey = "acme/app@0123456:a.svg"
)

type fileHook struct{ calls [][]string }

func (h *fileHook) OnLinkFiles(_ context.Context, _ bson.ObjectID, added []string) error {
	h.calls = append(h.calls, added)
	return nil
}

// Every way that a file link comes, changes or goes tells the hook.
func TestLinkFilesHook(t *testing.T) {
	file := []taskmodel.Link{{Kind: taskmodel.LinkFile, URL: fileURL}}
	add := func(kind, url string) func(*TaskService, string) error {
		return func(s *TaskService, id string) error {
			_, err := s.AddLink(testCtx(), id, taskmodel.Link{Kind: kind, URL: url})
			return err
		}
	}
	update := func(links ...taskmodel.Link) func(*TaskService, string) error {
		return func(s *TaskService, id string) error {
			_, err := s.Update(testCtx(), id, &task.UpdateInput{Links: &links})
			return err
		}
	}
	for name, c := range map[string]struct {
		has  []taskmodel.Link
		do   func(*TaskService, string) error
		want [][]string
	}{
		"added":                {nil, add("", fileURL), [][]string{{fileKey}}},
		"added again":          {file, add(taskmodel.LinkFile, fileURL), [][]string{{fileKey}}},
		"became a doc":         {file, add(taskmodel.LinkDoc, fileURL), [][]string{{}}},
		"another link":         {file, add("", "https://example.com"), nil},
		"in a list":            {nil, update(file...), [][]string{{fileKey}}},
		"list without it":      {file, update(), [][]string{{}}},
		"list as it was":       {file, update(file...), nil},
		"the task was deleted": {file, func(s *TaskService, id string) error { return s.Delete(testCtx(), id) }, [][]string{{}}},
		"removed": {file, func(s *TaskService, id string) error {
			_, err := s.RemoveLink(testCtx(), id, fileURL)
			return err
		}, [][]string{{}}},
	} {
		t.Run(name, func(t *testing.T) {
			id := bson.NewObjectID()
			store := &mockStorage{updateFn: func(context.Context, *taskmodel.Task) error { return nil }, softDeleteFn: func(context.Context, bson.ObjectID) error { return nil }, findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
				return &taskmodel.Task{ID: id, TenantID: "tenant-1", Key: "DEMO-1", Title: "A task", Status: "todo", Links: c.has}, nil
			}}
			svc, _ := newTestService(t, store, &mockProjectStorage{})
			hook := &fileHook{}
			svc.SetLinkFilesHook(hook)
			require.NoError(t, c.do(svc, id.Hex()))
			require.Len(t, hook.calls, len(c.want))
			for i, want := range c.want {
				assert.ElementsMatch(t, want, hook.calls[i])
			}
		})
	}
}

// The read cannot start, say because Temporal is down: the edit is kept all the same.
func TestLinkFilesHook_AFailureNeverFailsTheEdit(t *testing.T) {
	id := bson.NewObjectID()
	file := []taskmodel.Link{{Kind: taskmodel.LinkFile, URL: fileURL}}
	for name, c := range map[string]struct {
		has []taskmodel.Link
		do  func(*TaskService) (*taskmodel.Task, error)
	}{
		"add": {nil, func(s *TaskService) (*taskmodel.Task, error) { return s.AddLink(testCtx(), id.Hex(), file[0]) }},
		"update": {nil, func(s *TaskService) (*taskmodel.Task, error) {
			return s.Update(testCtx(), id.Hex(), &task.UpdateInput{Links: &file})
		}},
		"remove": {file, func(s *TaskService) (*taskmodel.Task, error) { return s.RemoveLink(testCtx(), id.Hex(), fileURL) }},
	} {
		t.Run(name, func(t *testing.T) {
			store := &mockStorage{updateFn: func(context.Context, *taskmodel.Task) error { return nil }, findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
				return &taskmodel.Task{ID: id, TenantID: "tenant-1", Key: "DEMO-1", Title: "A task", Status: "todo", Links: c.has}, nil
			}}
			svc, _ := newTestService(t, store, &mockProjectStorage{})
			hook := mocks.NewLinkFilesHook(t)
			hook.EXPECT().OnLinkFiles(mock.Anything, id, mock.Anything).Return(errors.New("temporal is down")).Once()
			svc.SetLinkFilesHook(hook)
			_, err := c.do(svc)
			require.NoError(t, err)
		})
	}
}

// A file is read with the GitHub access of the person on the link, so whoever
// makes a link a file is that person.
func TestStampLinkAuthors_FileBelongsToWhoMadeIt(t *testing.T) {
	bob := actor.WithPerson(actor.Set(testCtx(), actor.Actor{ID: "bob", Type: actor.TypeUser}), "bob")
	stamp := func(was, now string) string {
		links := []taskmodel.Link{{Kind: now, URL: fileURL}}
		stampLinkAuthors(bob, []taskmodel.Link{{Kind: was, URL: fileURL, ByPerson: "alice"}}, links)
		return links[0].ByPerson
	}
	assert.Equal(t, "bob", stamp(taskmodel.LinkDoc, taskmodel.LinkFile))
	assert.Equal(t, "alice", stamp(taskmodel.LinkFile, taskmodel.LinkFile))
	assert.Equal(t, "alice", stamp(taskmodel.LinkFile, taskmodel.LinkDoc))
}
