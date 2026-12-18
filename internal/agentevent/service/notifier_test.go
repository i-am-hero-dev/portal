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

type notified struct{ tenantID, taskID string }

type recordingNotifier struct{ got []notified }

func (r *recordingNotifier) AgentActivity(tenantID, taskID string) {
	r.got = append(r.got, notified{tenantID, taskID})
}

// Only events that belong to a task push to the page; unbound ones (every
// session on the machine posts them) must not wake up any card.
func TestService_Ingest_NotifiesOnlyBoundSessionEvents(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-30", ProjectID: bson.NewObjectID()}
	n := &recordingNotifier{}
	svc, err := service.New(service.Config{
		Storage: newMemStore(), Tasks: areaTasks{map[string]*taskmodel.Task{task.Key: task}},
		Notifier: n, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "u1")

	ingest(ctx, t, svc, hook("SessionStart", "", ""))
	assert.Empty(t, n.got, "unbound event")

	ingest(ctx, t, svc, hook("PostToolUse", model.ToolClaimTask, "HERO-30"))
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	want := notified{"u1", task.ID.Hex()}
	assert.Equal(t, []notified{want, want}, n.got)
}
