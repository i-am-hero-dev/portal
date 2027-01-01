package reaction

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
)

// activity is what the hooks of the sessions reported: every actor is the reporter's session.
func (p *past) activity(t *testing.T) *MockActivity {
	t.Helper()
	m := NewMockActivity(t)
	m.EXPECT().SessionOfActor(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, string, time.Time) (string, error) { return p.reporter, nil }).Maybe()
	m.EXPECT().SessionsOfActor(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.EXPECT().WorkedBetween(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, id string, from, to time.Time) (bool, error) {
			return slices.ContainsFunc(p.work[id], func(at time.Time) bool { return at.After(from) && !at.After(to) }), nil
		}).Maybe()
	return m
}
