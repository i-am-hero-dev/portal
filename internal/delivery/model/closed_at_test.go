package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClosedAt(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 12, m, 0, 0, time.UTC) }
	d := &Delivery{TaskKey: "DEMO-1"}
	event := func(state string, m int) *PR {
		p := PR{Repo: "acme/shop", Number: 7, Branch: "hero/DEMO-1", State: state, HeadSHA: "a", At: at(m)}
		d.FollowPR(&p, &HeadEvent{Repo: p.Repo, Head: "a", Opened: m == 0, At: p.At})
		return d.FindPR("acme/shop", 7)
	}
	assert.False(t, event(PROpen, 0).ClosedBefore(at(9)))
	assert.Equal(t, at(1), event(PRClosed, 1).ClosedAt)
	pr := event(PRClosed, 5)
	assert.Equal(t, at(1), pr.ClosedAt, "a label is no close")
	assert.True(t, pr.ClosedBefore(at(2)))
	assert.False(t, pr.ClosedBefore(at(1)))
	assert.Zero(t, event(PROpen, 6).ClosedAt)
	require.NoError(t, d.Confirm(pr, pr.ReadAs(Live{SHA: "a", State: PRClosed}, true), at(7)))
	assert.Equal(t, at(7), pr.ClosedAt, "read from GitHub")

	old := &PR{State: PRClosed, At: at(3)}
	assert.True(t, old.ClosedBefore(at(4)), "a record from before the field")
	assert.False(t, old.ClosedBefore(at(2)))
	assert.False(t, (&PR{State: PRClosed}).ClosedBefore(at(9)))
}
