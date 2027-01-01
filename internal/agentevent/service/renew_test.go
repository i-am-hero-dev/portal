package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// fakeRenewer records which tasks were asked to renew.
type fakeRenewer struct{ ids []string }

func (f *fakeRenewer) RenewClaimFromSession(_ context.Context, id string) (bool, error) {
	f.ids = append(f.ids, id)
	return true, nil
}

func newRenewSvc(t *testing.T, store *memStore, r *fakeRenewer, task *taskmodel.Task) *service.Service {
	t.Helper()
	svc, err := service.New(service.Config{
		Storage: store, Tasks: areaTasks{map[string]*taskmodel.Task{task.Key: task}},
		Renewer: r, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	return svc
}

func TestService_Renew_BoundSessionEventRenewsTheTaskClaim(t *testing.T) {
	r := &fakeRenewer{}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-37"}
	svc := newRenewSvc(t, newMemStore(), r, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("SessionStart", "", ""))
	assert.Empty(t, r.ids, "a session not bound to a task renews nothing")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-37"))
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	ingest(ctx, t, svc, hook("UserPromptSubmit", "", ""))
	assert.Equal(t, []string{task.ID.Hex(), task.ID.Hex(), task.ID.Hex()}, r.ids)
}

func TestService_Renew_StopSessionEndAndReleaseDoNotRenew(t *testing.T) {
	r := &fakeRenewer{}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-37"}
	svc := newRenewSvc(t, newMemStore(), r, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-37"))
	r.ids = nil

	ingest(ctx, t, svc, hook("Stop", "", ""))
	assert.Empty(t, r.ids, "Stop")
	ingest(ctx, t, svc, hook("PostToolUse", model.ToolReleaseTask, "HERO-37"))
	assert.Empty(t, r.ids, "release unbinds, nothing to keep alive")
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	assert.Empty(t, r.ids, "unbound after release")
}

func TestService_Renew_SessionEndDoesNotRenew(t *testing.T) {
	r := &fakeRenewer{}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-37"}
	svc := newRenewSvc(t, newMemStore(), r, task)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-37"))
	r.ids = nil
	ingest(ctx, t, svc, hook("SessionEnd", "", ""))
	assert.Empty(t, r.ids)
}

func TestService_Renew_NilRenewerIsAllowed(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-37"}
	svc := newSvc(t, newMemStore(), task)
	ctx := tenant.Set(context.Background(), "u1")
	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-37"))
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
}
