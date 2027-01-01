package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/admin/model"
)

// The waiter is up only when Temporal answered and the newest poll is inside
// the window; an unanswered question is never "up".
func TestWaiter_Up(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) *time.Time { v := now.Add(-ago); return &v }
	for name, tc := range map[string]struct {
		w    model.Waiter
		want bool
	}{
		"fresh poll":        {model.Waiter{Known: true, LastPollAt: at(20 * time.Second)}, true},
		"just inside":       {model.Waiter{Known: true, LastPollAt: at(model.WaiterWindow - time.Second)}, true},
		"exactly the limit": {model.Waiter{Known: true, LastPollAt: at(model.WaiterWindow)}, false},
		"old poll":          {model.Waiter{Known: true, LastPollAt: at(time.Hour)}, false},
		"no poller":         {model.Waiter{Known: true}, false},
		"not asked":         {model.Waiter{LastPollAt: at(time.Second)}, false},
	} {
		assert.Equal(t, tc.want, tc.w.Up(now), name)
	}
}
