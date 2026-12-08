package activities

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agent/model"
)

// mockStaleService implements agent.StaleDetectionService for activity tests.
type mockStaleService struct {
	results []agentmodel.StaleDetectionResult
	err     error
}

func (m *mockStaleService) DetectStale(_ context.Context, _, _ string) (*agentmodel.StaleDetectionResult, error) {
	return nil, nil
}

func (m *mockStaleService) DetectStaleAllProjects(_ context.Context) ([]agentmodel.StaleDetectionResult, error) {
	return m.results, m.err
}

func (m *mockStaleService) ClearStaleFlag(_ context.Context, _ string) error { return nil }
func (m *mockStaleService) SnoozeTask(_ context.Context, _ string) error     { return nil }
func (m *mockStaleService) GetStaleCount(_ context.Context, _ string) (int, error) {
	return 0, nil
}

func (m *mockStaleService) ListStaleTasks(_ context.Context, _ string) ([]agentmodel.StaleTaskInfo, error) {
	return nil, nil
}

// TestDetectStaleAllProjects_ReturnsTotalCount verifies the activity sums
// stale task counts across all project results.
func TestDetectStaleAllProjects_ReturnsTotalCount(t *testing.T) {
	svc := &mockStaleService{
		results: []agentmodel.StaleDetectionResult{
			{StaleTasks: []agentmodel.StaleTaskInfo{{TaskKey: "A-1"}, {TaskKey: "A-2"}}},
			{StaleTasks: []agentmodel.StaleTaskInfo{{TaskKey: "B-1"}}},
		},
	}
	act := NewStaleDetectionActivities(svc, zap.NewNop())

	total, err := act.DetectStaleAllProjects(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 3, total)
}

// TestDetectStaleAllProjects_NoStale verifies zero is returned when no projects
// have stale tasks.
func TestDetectStaleAllProjects_NoStale(t *testing.T) {
	svc := &mockStaleService{results: nil}
	act := NewStaleDetectionActivities(svc, zap.NewNop())

	total, err := act.DetectStaleAllProjects(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, total)
}

// TestDetectStaleAllProjects_Error verifies the activity propagates service errors.
func TestDetectStaleAllProjects_Error(t *testing.T) {
	svc := &mockStaleService{err: assert.AnError}
	act := NewStaleDetectionActivities(svc, zap.NewNop())

	_, err := act.DetectStaleAllProjects(context.Background())
	require.Error(t, err)
}
