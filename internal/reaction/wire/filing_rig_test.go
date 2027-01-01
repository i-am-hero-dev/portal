//go:build integration

package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	"iamhero.dev/internal/event"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/reaction/wire/mocks"
	"iamhero.dev/internal/task/followup"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
)

const hubURL = "http://hub.test"

// filingRig is a reviewed task with the real services of tasks, comments and follow-ups on
// storage mocks, which each case tells what to expect, and a Redis that can be away.
type filingRig struct {
	t        *testing.T
	ctx      context.Context
	redis    *miniredis.Miniredis
	rdb      *redis.Client
	tasks    *tasksvc.TaskService
	comments *tasksvc.CommentServiceImpl
	projects *projectmocks.Storage
	store    *taskmocks.Storage
	links    *taskmocks.LinkStorage
	said     *taskmocks.CommentStorage
	marks    *mocks.ReviewMarks
	project  *projectmodel.Project
	reviewed *taskmodel.Task
}

func newFilingRig(t *testing.T) *filingRig {
	log := zap.NewNop()
	r := &filingRig{
		t: t, ctx: tenant.Set(t.Context(), "alice"), redis: miniredis.RunT(t), projects: projectmocks.NewStorage(t),
		store: taskmocks.NewStorage(t), links: taskmocks.NewLinkStorage(t), said: taskmocks.NewCommentStorage(t), marks: mocks.NewReviewMarks(t),
	}
	r.rdb = redis.NewClient(&redis.Options{Addr: r.redis.Addr(), MaxRetries: -1})
	t.Cleanup(func() { assert.NoError(t, r.rdb.Close()) })
	var err error
	r.tasks, err = tasksvc.New(tasksvc.Config{Storage: r.store, ProjectStorage: r.projects, Publisher: event.NewNoopPublisher(log), AuditService: auditmocks.NewService(t), Logger: log})
	require.NoError(t, err)
	r.comments, err = tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: r.said, TaskStorage: r.store, Publisher: event.NewNoopPublisher(log), Logger: log})
	require.NoError(t, err)
	r.project = &projectmodel.Project{ID: bson.NewObjectID(), TenantID: "alice", Name: "Shop", Key: "DEMO"}
	r.reviewed = r.task(1, "Price list")
	return r
}

// of is the same rig for another person, with their project and reviewed task.
func (r *filingRig) of(person string) *filingRig {
	other := *r
	other.ctx = tenant.Set(r.t.Context(), person)
	other.project = &projectmodel.Project{ID: bson.NewObjectID(), TenantID: person, Name: "Shop", Key: "DEMO"}
	other.reviewed = other.task(1, "Price list")
	return &other
}

// task is a stored task of the person; no storage call gives it unless a case says so.
func (r *filingRig) task(number int64, title string) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), TenantID: tenant.Get(r.ctx), ProjectID: r.project.ID, Number: number,
		Key: taskKey(number), Title: title, Status: taskmodel.StatusTodo}
}

// copyOf is v as the database gives it back.
func copyOf[T any](t *testing.T, v *T) *T {
	t.Helper()
	raw, err := bson.Marshal(v)
	require.NoError(t, err)
	out := new(T)
	require.NoError(t, bson.Unmarshal(raw, out))
	return out
}

// checks is a new instance, as after a restart: it knows only what is stored.
func (r *filingRig) checks() *Checks {
	return &Checks{Comments: r.comments, Marks: r.marks, Tasks: r.tasks, FollowUps: r.followUps(), Log: zap.NewNop()}
}

func (r *filingRig) followUps() *followup.Service {
	return followup.New(r.tasks, tasksvc.NewLinkQueryService(r.links), followup.NewRedisLock(r.rdb, zap.NewNop()), hubURL)
}

var errWrite = errors.New("the write failed")
