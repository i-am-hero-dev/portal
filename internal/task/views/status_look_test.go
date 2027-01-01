package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The status word and dot of a row: one table for the Next actions rows and
// the search results, which both call StatusLook.
func TestStatusLook(t *testing.T) {
	now := utc.Now()
	live := &model.Claim{ActorID: "a", ExpiresAt: now.Add(time.Hour)}
	gone := &model.Claim{ActorID: "a", ExpiresAt: now.Add(-time.Minute)}
	tests := []struct {
		name      string
		task      *model.Task
		wantLabel string
		wantDot   string
	}{
		{"todo", &model.Task{Status: model.StatusTodo}, "todo", "t-dot-todo"},
		{"in progress", &model.Task{Status: model.StatusInProgress}, "in progress", "t-dot-prog"},
		{"review", &model.Task{Status: model.StatusReview}, "review", "t-dot-other"},
		{"cancelled", &model.Task{Status: model.StatusCancelled}, "cancelled", "t-dot-other"},
		{"done", &model.Task{Status: model.StatusDone}, "done", "t-dot-done"},
		{"held", &model.Task{Status: model.StatusTodo, Claim: live}, "claimed", "t-dot-claim"},
		{"held, in review", &model.Task{Status: model.StatusReview, Claim: live}, "claimed", "t-dot-claim"},
		{"expired claim", &model.Task{Status: model.StatusTodo, Claim: gone}, "todo", "t-dot-todo"},
		{"on hold", &model.Task{Status: model.StatusHold, HeldFrom: model.StatusReview}, "hold", "t-dot-hold"},
		{"on hold, but an agent works on it", &model.Task{Status: model.StatusHold, Claim: live}, "claimed", "t-dot-claim"},
		{"done wins over a live claim", &model.Task{Status: model.StatusDone, Claim: live}, "done", "t-dot-done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label, dot := StatusLook(tt.task, now)
			assert.Equal(t, tt.wantLabel, label)
			assert.Equal(t, tt.wantDot, dot)
		})
	}
}
