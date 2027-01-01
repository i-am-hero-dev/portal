//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// releaseRig is a Codex session "s1" with the tasks A, B and C. Its claims are
// changed as the task service does it: before anybody hears of it.
type releaseRig struct {
	t     *testing.T
	ctx   context.Context
	store *storage.MongoStorage
	svc   *service.Service
	now   time.Time
	tasks map[string]*taskmodel.Task
	// afterClaims runs once, when the claims were read and nothing is written yet.
	afterClaims func()
}

func newReleaseRig(t *testing.T) *releaseRig {
	t.Helper()
	return newReleaseRigOn(t, dockermongo.PackageDatabase(t))
}

func newReleaseRigOn(t *testing.T, ses *mg.Session) *releaseRig {
	t.Helper()
	r := &releaseRig{
		t: t, store: storage.NewMongoStorage(ses), now: base,
		ctx: tenant.Set(t.Context(), "tenant-"+bson.NewObjectID().Hex()), tasks: map[string]*taskmodel.Task{},
	}
	require.NoError(t, r.store.EnsureIndexes(r.ctx))
	for _, key := range []string{"A", "B", "C"} {
		r.tasks[key] = &taskmodel.Task{ID: bson.NewObjectID(), Key: key}
	}
	claims := mocks.NewClaimReader(t)
	claims.EXPECT().ByIDs(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) (out []*taskmodel.Task, _ error) {
		for _, id := range ids {
			for _, task := range r.tasks {
				if task.ID == id {
					read := *task
					out = append(out, &read)
				}
			}
		}
		if f := r.afterClaims; f != nil {
			r.afterClaims = nil
			f()
		}
		return out, nil
	}).Maybe()
	var err error
	r.svc, err = service.New(service.Config{
		Storage: r.store, Intervals: r.store, Claims: claims, Tasks: mapTasks(r.tasks), Logger: zap.NewNop(), Clock: func() time.Time { return r.now },
	})
	require.NoError(t, err)
	return r
}

func (r *releaseRig) at(sec float64) time.Time {
	r.now = base.Add(time.Duration(sec * float64(time.Second)))
	return r.now
}

func (r *releaseRig) hook(sec float64, event, tool, key string) {
	r.t.Helper()
	r.at(sec)
	_, err := r.svc.Ingest(r.ctx, &agentevent.IngestInput{Payload: hook(event, tool, key), Machine: "mac"})
	require.NoError(r.t, err)
}

func (r *releaseRig) lease(key, holder string, sec float64) {
	at := base.Add(time.Duration(sec * float64(time.Second)))
	r.tasks[key].Claim = &taskmodel.Claim{ActorID: holder, OwnerID: tenant.Get(r.ctx), ClaimedAt: at, ExpiresAt: at.Add(24 * time.Hour)}
}

// claim is claim_task as the MCP tool and then the hook handle it.
func (r *releaseRig) claim(sec float64, key string) {
	r.t.Helper()
	r.lease(key, "tok#s1", sec)
	b := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks[key].ID, TaskKey: key}
	require.NoError(r.t, r.store.BindInterval(r.ctx, "s1", b, r.at(sec)))
	r.hook(sec, "PostToolUse", model.ToolClaimTask, key)
}

// told is one path that hears of a release.
type told func(r *releaseRig, sec float64, key string)

func byTool(r *releaseRig, sec float64, key string) {
	r.t.Helper()
	require.NoError(r.t, r.svc.EndTask(r.ctx, "s1", model.Binding{TaskID: r.tasks[key].ID, TaskKey: key}, r.at(sec)))
}

func byHook(r *releaseRig, sec float64, key string) {
	r.t.Helper()
	r.hook(sec, "PostToolUse", model.ToolReleaseTask, key)
}

func byOldHook(r *releaseRig, sec float64, _ string) {
	r.t.Helper()
	r.hook(sec, "PostToolUse", model.ToolReleaseTask, "")
}

func (r *releaseRig) release(sec float64, key string, by ...told) {
	r.t.Helper()
	r.tasks[key].Claim = nil
	for i, tell := range by {
		tell(r, sec+float64(i), key)
	}
}

// open names the task of the session row and those with an open interval.
func (r *releaseRig) open() (bound string, open []string) {
	r.t.Helper()
	row, err := r.store.FindSession(r.ctx, "s1")
	require.NoError(r.t, err)
	ivs, err := r.store.IntervalsForSession(r.ctx, "s1")
	require.NoError(r.t, err)
	for i := range ivs {
		if ivs[i].To == nil {
			open = append(open, ivs[i].TaskKey)
		}
	}
	return row.TaskKey, open
}

// covers names the tasks that an answer at this moment counts for.
func (r *releaseRig) covers(sec float64) (keys []string) {
	r.t.Helper()
	ivs, err := r.store.IntervalsForSession(r.ctx, "s1")
	require.NoError(r.t, err)
	for i := range ivs {
		if ivs[i].Covers(base.Add(time.Duration(sec * float64(time.Second)))) {
			keys = append(keys, ivs[i].TaskKey)
		}
	}
	return keys
}

func (r *releaseRig) works(on string) {
	r.t.Helper()
	bound, open := r.open()
	require.Equal(r.t, on, bound)
	if on == "" {
		require.Empty(r.t, open)
		return
	}
	require.Equal(r.t, []string{on}, open)
}
