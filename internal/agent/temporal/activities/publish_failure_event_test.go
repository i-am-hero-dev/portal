package activities

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	eventmodel "iamhero.dev/internal/event/model"
)

// --- inline mocks for publish_failure_event tests ---

// mockPublisherFailure records Publish calls and can simulate errors.
type mockPublisherFailure struct {
	publishCalled bool
	lastEvent     *eventmodel.Event
	returnErr     error
}

func (m *mockPublisherFailure) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.publishCalled = true
	m.lastEvent = evt
	return m.returnErr
}

func (m *mockPublisherFailure) Close() error { return nil }

func TestPublishFailureEvent_HappyPath(t *testing.T) {
	pub := &mockPublisherFailure{}
	a := &PlanningActivities{
		publisher: pub,
		log:       zaptest.NewLogger(t),
	}

	err := a.publishFailureEvent(context.Background(), PublishFailureInput{
		TenantID:      "tenant-1",
		ProjectID:     "proj-abc",
		TaskID:        "task-xyz",
		PlanningRunID: "run-123",
		ErrorMessage:  "LLM rate limited",
		FailedStep:    "analyzeWithLLM",
	})

	require.NoError(t, err)
	assert.True(t, pub.publishCalled)
	assert.Equal(t, "agent.analysis.failed", pub.lastEvent.EventType)
	assert.Equal(t, "tenant-1", pub.lastEvent.TenantID)
}

func TestPublishFailureEvent_NilPublisher_NoOp(t *testing.T) {
	a := &PlanningActivities{
		publisher: nil,
		log:       zaptest.NewLogger(t),
	}

	err := a.publishFailureEvent(context.Background(), PublishFailureInput{
		TenantID:      "tenant-1",
		ProjectID:     "proj-abc",
		TaskID:        "task-xyz",
		PlanningRunID: "run-123",
		ErrorMessage:  "timeout",
		FailedStep:    "gatherContext",
	})

	require.NoError(t, err)
	// No panic, no error — nil publisher is gracefully handled.
}

func TestPublishFailureEvent_PublishError_ReturnsError(t *testing.T) {
	pub := &mockPublisherFailure{
		returnErr: fmt.Errorf("redis unavailable"),
	}
	a := &PlanningActivities{
		publisher: pub,
		log:       zaptest.NewLogger(t),
	}

	err := a.publishFailureEvent(context.Background(), PublishFailureInput{
		TenantID:      "tenant-1",
		ProjectID:     "proj-abc",
		TaskID:        "task-xyz",
		PlanningRunID: "run-123",
		ErrorMessage:  "LLM error",
		FailedStep:    "generateSubtasks",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "publish failure event")
	assert.True(t, pub.publishCalled)
}
