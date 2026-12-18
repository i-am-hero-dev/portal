package model

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestDefaultThresholds_Values(t *testing.T) {
	th := DefaultStaleThresholds()
	assert.Equal(t, 14, th.TodoDays)
	assert.Equal(t, 7, th.InProgressDays)
	assert.Equal(t, 5, th.ReviewDays)
}

func TestThresholdForStatus_AllStatuses(t *testing.T) {
	th := DefaultStaleThresholds()

	tests := []struct {
		status string
		want   int
	}{
		{taskmodel.StatusTodo, 14},
		{taskmodel.StatusInProgress, 7},
		{taskmodel.StatusReview, 5},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			assert.Equal(t, tt.want, th.ThresholdForStatus(tt.status))
		})
	}
}

func TestThresholdForStatus_DoneReturnsZero(t *testing.T) {
	th := DefaultStaleThresholds()
	assert.Equal(t, 0, th.ThresholdForStatus(taskmodel.StatusDone))
}

func TestThresholdForStatus_UnknownStatusReturnsZero(t *testing.T) {
	th := DefaultStaleThresholds()
	assert.Equal(t, 0, th.ThresholdForStatus("unknown"))
	assert.Equal(t, 0, th.ThresholdForStatus(""))
}
