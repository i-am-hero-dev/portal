package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// The page budget needs both reads at once: each ends only after the other has started.
func TestForm_ReadsStateAndSessionsAtOnce(t *testing.T) {
	w := newWorld(t)
	stateAsked, sessionsAsked := make(chan struct{}), make(chan struct{})
	meet := func(mine, other chan struct{}) {
		close(mine)
		select {
		case <-other:
		case <-time.After(5 * time.Second):
			assert.Fail(t, "the two reads run one after the other")
		}
	}
	w.onStateRead = func() { meet(stateAsked, sessionsAsked) }
	w.onSessionsRead = func() { meet(sessionsAsked, stateAsked) }

	_, _, err := w.svc.Form(w.ctx, w.project)

	require.NoError(t, err)
}

// A choice stored between the two reads is in the shown settings but not in the list.
func TestForm_ReadsTheChosenOfTheShownSettings(t *testing.T) {
	for name, chosen := range map[string]func(*model.Settings){
		"for tasks":   func(s *model.Settings) { s.Sessions = []string{"late"} },
		"for reviews": func(s *model.Settings) { s.Reviewers = []string{"late"} },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.on()
			chosen(&w.set)
			w.open = []orchestrator.Session{{ID: "s1"}}
			w.sessions.EXPECT().SessionsByID(mock.Anything, w.project, []string{"late"}).
				Return([]orchestrator.Session{{ID: "late", NoReview: true}}, nil).Once()

			st, open, err := w.svc.Form(w.ctx, w.project)

			require.NoError(t, err)
			assert.Equal(t, w.set.Version, st.Settings.Version)
			assert.Equal(t, []orchestrator.Session{{ID: "s1"}, {ID: "late", NoReview: true}}, open)
		})
	}
}

// The list was read with older settings: what ended and is not chosen in the shown ones leaves it.
func TestForm_DropsAnEndedSessionThatIsNotChosenAnyMore(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.set.Sessions = []string{"kept"}
	w.open = []orchestrator.Session{{ID: "kept", Ended: true}, {ID: "out", Ended: true}, {ID: "s1"}}

	_, open, err := w.svc.Form(w.ctx, w.project)

	require.NoError(t, err)
	assert.Equal(t, []orchestrator.Session{{ID: "kept", Ended: true}, {ID: "s1"}}, open)
}

func TestForm_AFailedReadIsAnError(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.set.Sessions = []string{"late"}
	w.open = nil
	w.sessions.EXPECT().SessionsByID(mock.Anything, w.project, []string{"late"}).
		Return(nil, context.DeadlineExceeded).Once()

	_, _, err := w.svc.Form(w.ctx, w.project)

	require.ErrorIs(t, err, context.DeadlineExceeded)
}
