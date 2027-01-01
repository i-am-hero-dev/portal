package temporal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// The review of an epic waits for its machine through a night.
func TestOverdue_EpicReviewWaitsForItsMachine(t *testing.T) {
	now := utc.Now()
	r := &model.Run{State: model.RunQueued, ReviewTasks: []string{"DEMO-2"}, CreatedAt: now.Add(-11 * time.Hour)}
	require.Empty(t, Overdue(r, now))
	require.Contains(t, Overdue(r, now.Add(2*time.Hour)), "within 12 hours")
	r.CommitReview = &model.CommitReview{}
	require.Contains(t, Overdue(r, now), "within 60 minutes", "less than the review has")
	require.Empty(t, Overdue(r, r.CreatedAt.Add(50*time.Minute)))
	r.ReviewTasks, r.CommitReview = nil, nil
	require.NotEmpty(t, Overdue(r, now))
}

// A queued run that no computer may take before the reset has its whole time after it.
func TestOverdue_AQueuedRunAtTheLimit(t *testing.T) {
	now := utc.Now()
	for _, r := range []*model.Run{{}, {Review: &model.ReviewJob{}}, {CommitReview: &model.CommitReview{}}, {ReviewTasks: []string{"DEMO-2"}}} {
		r.State, r.CreatedAt = model.RunQueued, now.Add(-24*time.Hour)
		require.NotEmpty(t, Overdue(r, now))
		r.Held = &model.LimitWait{At: r.CreatedAt, Until: now.Add(72 * time.Hour)}
		require.Empty(t, Overdue(r, now))
		require.Empty(t, Overdue(r, r.Held.Until.Add(LeaseTimeout)))
		require.NotEmpty(t, Overdue(r, r.Held.Until.Add(24*time.Hour)))
	}
}
