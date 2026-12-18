package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestApplySomeday_Rules(t *testing.T) {
	reason := "waiting for the graph rewrite"
	empty := ""
	long := strings.Repeat("x", 501)
	cases := []struct {
		name   string
		status string
		claim  bool
		reason *string
		want   error
	}{
		{"todo parks without reason", model.StatusTodo, false, nil, nil},
		{"in progress needs reason", model.StatusInProgress, false, &empty, task.ErrSomedayReason},
		{"review with reason", model.StatusReview, false, &reason, nil},
		{"done is reopened first", model.StatusDone, false, nil, task.ErrSomedayClosed},
		{"cancelled is reopened first", model.StatusCancelled, false, nil, task.ErrSomedayClosed},
		{"already someday", model.StatusSomeday, false, nil, task.ErrAlreadySomeday},
		{"claimed task", model.StatusTodo, true, nil, task.ErrSomedayHeld},
		{"reason too long", model.StatusTodo, false, &long, task.ErrSomedayReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tk := &model.Task{Status: tc.status}
			if tc.claim {
				tk.Claim = &model.Claim{ExpiresAt: utc.Now().Add(time.Hour)}
			}
			err := applySomeday(tk, tc.reason)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Equal(t, tc.status, tk.Status)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, model.StatusSomeday, tk.Status)
		})
	}
}
