package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The end of the 10 minutes is no event, so the look before it says when it is.
func TestWake_LooksAgainWhenThePauseIsLongEnough(t *testing.T) {
	r := newHand(t, "one")
	due := r.now.Add(3 * time.Minute)
	events := mocks.NewEvents(t)
	events.EXPECT().Declined(mock.Anything, r.set.ProjectID, declinedAfter, r.now).Return(nil, due, nil).Once()
	r.svc.cfg.Events = events
	assert.Equal(t, due, r.svc.endDeclined(context.Background(), r.set, r.now))
}

// Declines come first: a back that its author left goes to somebody else in the same look.
func TestWake_ABackThatItsAuthorLeft(t *testing.T) {
	r := newHand(t, "one", "two")
	r.declined = []orchestrator.Declined{{TaskKey: "DEMO-2", SessionID: "one"}}
	r.decline = func(*orchestrator.Declined) error {
		u := r.back("DEMO-2", taskmodel.PriorityMedium, "one")
		u.Author.Declined = true
		r.backs[0].Refused = []string{"one"}
		r.sees("one", "two")
		r.gives("two", u.Task)
		r.sees("one")
		return nil
	}
	r.look()
	assert.Equal(t, []string{"two:DEMO-2"}, r.takers())
}
