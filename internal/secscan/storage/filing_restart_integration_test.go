//go:build integration

package storage_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditstore "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/event"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/secscan/model"
	scanstore "iamhero.dev/internal/secscan/storage"
	"iamhero.dev/internal/secscan/tasks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// filerOn is the filer of the waiter, all of it on one session.
func filerOn(t *testing.T, ses *mg.Session) *tasks.Filer {
	t.Helper()
	log := zap.NewNop()
	storage := taskstore.NewMongoStorage(ses, log)
	audits := auditstore.NewMongoStorage(ses, log)
	tiers, err := tierwire.Build(t.Context(), ses, true, log)
	require.NoError(t, err)
	svc, err := tasksvc.New(tasksvc.Config{Storage: storage, ProjectStorage: projectstore.NewMongoStorage(ses, log), Publisher: event.NewNoopPublisher(log), AuditService: audits, Logger: log})
	require.NoError(t, err)
	return &tasks.Filer{Store: scanstore.New(ses), Tiers: tiers, Log: log, Tasks: struct {
		*tasksvc.TaskService
		tasks.Finder
	}{svc, storage}}
}

// A process that stops between the insert of the task and the link leaves the finding
// waiting, and the filers that come next link that task.
func TestMongo_FilingStoppedBetweenTheInsertAndTheLink(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(t.Context(), "alice")
	log := zap.NewNop()
	found, stored := scanstore.New(ses), taskstore.NewMongoStorage(ses, log)
	require.NoError(t, found.EnsureIndexes(ctx))
	require.NoError(t, stored.EnsureIndexes(ctx))
	project := &projectmodel.Project{TenantID: "alice", Name: "Demo", Key: "DEMO"}
	require.NoError(t, projectstore.NewMongoStorage(ses, log).Create(ctx, project))
	require.NoError(t, found.AddFindings(ctx, []model.Finding{{ProjectID: project.ID, Repo: "acme/shop", SHA: "a1b2c3d4", Rule: "exec", Path: "cmd/run.go", PathID: "p1", Line: 12, FoundAt: utc.Now()}}))
	made := func() []taskmodel.Task {
		t.Helper()
		cur, err := ses.Collection("tasks").Find(ctx, bson.D{})
		require.NoError(t, err)
		var out []taskmodel.Task
		require.NoError(t, cur.All(ctx, &out))
		return out
	}

	db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("tasks").Database().Name())
	running, stop := context.WithCancel(t.Context())
	defer stop()
	db.After("tasks", 1, stop)
	filed, failed, err := filerOn(t, db.Session()).FileWaiting(running)
	require.NoError(t, err)
	require.Equal(t, []int{0, 1}, []int{filed, failed})
	require.Len(t, made(), 1, "the task was inserted")
	waiting, err := found.Waiting(ctx, 10)
	require.NoError(t, err)
	require.Len(t, waiting, 1, "the finding was not linked")

	// Each filer is held at its link until both are there: both have read the waiting finding.
	var arrived atomic.Int32
	meet := make(chan struct{})
	hold := func() {
		if arrived.Add(1) == 2 {
			close(meet)
		}
		select {
		case <-meet:
		case <-time.After(10 * time.Second):
			t.Error("the other filer did not come to its link")
		}
	}
	done := make(chan []int, 2)
	for range 2 {
		own := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("tasks").Database().Name())
		own.Before("security_findings", 1, hold)
		filer := filerOn(t, own.Session())
		go func() {
			filed, failed, err := filer.FileWaiting(t.Context())
			assert.NoError(t, err)
			done <- []int{filed, failed}
		}()
	}
	for range 2 {
		assert.Equal(t, []int{1, 0}, <-done)
	}

	after := made()
	require.Len(t, after, 1)
	all, _, err := found.Findings(ctx, project.ID, 10)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "DEMO-1", after[0].Key)
	assert.Equal(t, after[0].Key, all[0].TaskKey)
	assert.False(t, all[0].Waits)
}
