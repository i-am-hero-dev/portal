package apps

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/apps/mocks"
	"iamhero.dev/internal/event"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The hub wires the task service as what frees the claims of an ended session.
// Which claims an end frees is checked in the agentevent and task packages.
func TestWireAgentEvents_AnEndedSessionFreesItsClaims(t *testing.T) {
	ses, _ := noDatabase(t, "find agent_sessions", "find agent_routes", "aggregate agent_events",
		"insert agent_events", "update agent_sessions", "update agent_session_tasks")
	tasks := mocks.NewEventTasks(t)
	log := zap.NewNop()
	hub, err := wireAgentEvents(t.Context(), ses, tasks, briefProjects{}, nil, event.NewNoopPublisher(log), nil, log)
	require.NoError(t, err)
	closed := utc.Now().Add(-time.Minute).Truncate(time.Millisecond)
	tasks.EXPECT().ReleaseEnded(inTenant("alice"), &taskmodel.EndedHolder{SessionID: "codex-a1", At: closed}).Return(nil).Once()

	ctx := actor.Set(tenant.Set(t.Context(), "alice"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "agent"})
	at := closed.Format(time.RFC3339Nano)
	_, err = hub.events.Ingest(ctx, &agentevent.IngestInput{Machine: "laptop", Payload: map[string]any{
		"session_id": "codex-a1", "hook_event_name": "SessionEnd", "cwd": "/work/demo", "closed_at": at, "checked_at": at,
	}})
	require.NoError(t, err)
}
