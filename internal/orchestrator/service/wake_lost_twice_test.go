package service_test

import "testing"

// Two reviews whose sessions did not start are no attempts: the heartbeat names the task
// again, although a run was told of it before them, and then not a third time.
func TestWake_TheHeartbeatNamesATaskWhoseReviewFailedToStartTwice(t *testing.T) { lostReviews(t, 2) }
