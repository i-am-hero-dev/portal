package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// checksRig is a service whose storage knows the given tasks and counts lookups.
func checksRig(reads *int, tasks ...*model.Task) *TaskService {
	find := func(ok func(*model.Task) bool) (*model.Task, error) {
		*reads++
		for _, t := range tasks {
			if ok(t) {
				return t, nil
			}
		}
		return nil, task.ErrTaskNotFound
	}
	return &TaskService{storage: &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Task, error) {
			return find(func(t *model.Task) bool { return t.ID == id })
		},
		findByKeyFn: func(_ context.Context, key string) (*model.Task, error) {
			return find(func(t *model.Task) bool { return t.Key == key })
		},
	}}
}

func TestResolveChecks_FormsOfTheTarget(t *testing.T) {
	build, self := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-12"}, bson.NewObjectID()
	reads := 0
	s := checksRig(&reads, build)
	for _, ref := range []string{"DEMO-12", " demo-12 ", "https://hub.example/t/DEMO-12", "https://hub.example/tasks/" + build.ID.Hex(), build.ID.Hex()} {
		links, err := model.NormalizeLinks([]model.Link{{Kind: "Checks", URL: ref}})
		require.NoError(t, err, ref)
		require.NoError(t, s.resolveChecks(testCtx(), self, nil, links), ref)
		assert.Equal(t, "DEMO-12", links[0].URL, ref)
		assert.Equal(t, model.ChecksKey(build.ID), links[0].Key, ref)
	}
}

func TestResolveChecks_Refused(t *testing.T) {
	build := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-12"}
	reads := 0
	s := checksRig(&reads, build)
	check := func(self bson.ObjectID, urls ...string) error {
		links := make([]model.Link, 0, len(urls))
		for _, u := range urls {
			links = append(links, model.Link{Kind: model.LinkChecks, URL: u})
		}
		return s.resolveChecks(testCtx(), self, nil, links)
	}
	var de *errx.Error
	require.ErrorAs(t, check(bson.NewObjectID(), "DEMO-99"), &de)
	assert.Equal(t, errx.KindNotFound, de.Kind(), "a task the caller cannot see is not found")
	requireValidation(t, check(build.ID, "DEMO-12"))
	requireValidation(t, check(bson.NewObjectID(), "javascript:alert(1)"))
	requireValidation(t, check(bson.NewObjectID(), "https://example.com/a"))
	requireValidation(t, check(bson.NewObjectID(), "DEMO-12", "demo-12"))

	self := bson.NewObjectID()
	build.Links = []model.Link{{Kind: model.LinkChecks, URL: "DEMO-1", Key: model.ChecksKey(self)}}
	requireValidation(t, check(self, "DEMO-12"))

	_, err := model.NormalizeLinks([]model.Link{{Kind: model.LinkChecks, URL: " "}})
	requireValidation(t, err)
	_, err = model.NormalizeLinks([]model.Link{{Kind: "doc", URL: "DEMO-12"}})
	requireValidation(t, err)
}

func TestResolveChecks_StoredLinkIsKept(t *testing.T) {
	reads := 0
	s := checksRig(&reads) // the target is gone
	old := []model.Link{{Kind: model.LinkChecks, URL: "DEMO-12", Key: "task:abc"}}
	next := []model.Link{{Kind: model.LinkChecks, URL: "DEMO-12", Title: "renamed"}}
	require.NoError(t, s.resolveChecks(testCtx(), bson.NewObjectID(), old, next))
	assert.Equal(t, "task:abc", next[0].Key)
	assert.Zero(t, reads)
}

type checksStorage struct {
	task.LinkStorage
	list []*model.Task
}

func (c checksStorage) FindChecks(context.Context, bson.ObjectID, int) ([]*model.Task, error) {
	return c.list, nil
}

func TestChecksOf_OpenFirstByDueDate(t *testing.T) {
	soon, later := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	got, err := NewLinkQueryService(checksStorage{list: []*model.Task{
		{Key: "DONE-NEW", Status: model.StatusDone}, {Key: "NO-DATE", Status: model.StatusTodo},
		{Key: "LATER", Status: model.StatusTodo, DueAt: &later}, {Key: "DONE-OLD", Status: model.StatusCancelled},
		{Key: "SOON", Status: model.StatusTodo, DueAt: &soon},
	}}).ChecksOf(testCtx(), bson.NewObjectID())
	require.NoError(t, err)
	keys := make([]string, 0, len(got))
	for _, c := range got {
		keys = append(keys, c.Key)
	}
	assert.Equal(t, []string{"SOON", "LATER", "NO-DATE", "DONE-NEW", "DONE-OLD"}, keys)
}
