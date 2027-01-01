package apps

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	appmocks "iamhero.dev/internal/apps/mocks"
	"iamhero.dev/internal/orchestrator/handout"
	handmocks "iamhero.dev/internal/orchestrator/handout/mocks"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// The settings page reads OpenSessions, the hand-out reads Hands: both say the same.
func TestOrchestrator_PageAndHandOutAgree(t *testing.T) {
	project := bson.NewObjectID()
	row := func(id string, seen time.Duration, manager bool) eventmodel.SessionRow {
		return eventmodel.SessionRow{
			Session: eventmodel.Session{SessionID: id, LastEventAt: utc.Now().Add(-seen)}, NoWork: manager, NoReview: manager,
			ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: project}},
		}
	}
	rows := []eventmodel.SessionRow{row("alive", time.Minute, false), row("gone", time.Hour, false), row("pm", time.Minute, true)}
	list, one := appmocks.NewSessionLister(t), handmocks.NewSessions(t)
	list.EXPECT().ListSessionsWith(mock.Anything, mock.Anything).Return(rows, nil)
	for i := range rows {
		one.EXPECT().GetSession(mock.Anything, rows[i].SessionID).Return(&rows[i], nil)
	}

	page, err := projectSessions{list: list, settings: chosenOf(t)}.OpenSessions(t.Context(), project)
	require.NoError(t, err)
	given, err := (&handout.Hands{Sessions: one}).Open(t.Context(), project, []string{"alive", "gone", "pm"})
	require.NoError(t, err)

	var shown []string
	for _, s := range page {
		if !s.Away() && !s.NoWork {
			shown = append(shown, s.ID)
		}
	}
	assert.Equal(t, []string{"alive"}, given)
	assert.Equal(t, given, shown)
}

// chosenOf are settings that choose these sessions for tasks.
func chosenOf(t *testing.T, ids ...string) *appmocks.ChosenReader {
	m := appmocks.NewChosenReader(t)
	m.EXPECT().Get(mock.Anything, mock.Anything).Return(&orchmodel.Settings{Sessions: ids}, nil).Maybe()
	return m
}

// A chosen session that newer ones pushed out of the recent list is shown with what it is.
func TestOpenSessions_ResolvesTheChosen(t *testing.T) {
	project := bson.NewObjectID()
	in := func(id string, seen time.Duration, projects ...eventmodel.ProjectRef) eventmodel.SessionRow {
		return eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id, LastEventAt: utc.Now().Add(-seen)}, ProjectsKnown: true, Projects: projects}
	}
	here := eventmodel.ProjectRef{ID: project}
	list := appmocks.NewSessionLister(t)
	list.EXPECT().ListSessionsWith(mock.Anything, []string{"recent", "week-old", "elsewhere"}).
		Return([]eventmodel.SessionRow{in("recent", time.Minute, here), in("week-old", 8*24*time.Hour, here), in("elsewhere", time.Minute)}, nil)

	got, err := projectSessions{list: list, settings: chosenOf(t, "recent", "week-old", "elsewhere")}.OpenSessions(t.Context(), project)
	require.NoError(t, err)

	require.Len(t, got, 3)
	assert.True(t, got[1].Expired(utc.Now()), "a week-old choice stays hidden")
	assert.True(t, got[2].Ended)
	assert.False(t, got[0].Away())
}
