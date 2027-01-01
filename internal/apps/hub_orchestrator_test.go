package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	appmocks "iamhero.dev/internal/apps/mocks"
)

// Only sessions that are open and work in the project can be chosen; when the
// rules were not read, that is an error and not an empty list.
func TestProjectSessions_OpenOnesOfTheProject(t *testing.T) {
	mine, other := bson.NewObjectID(), bson.NewObjectID()
	row := func(id string, project bson.ObjectID, closed bool) eventmodel.SessionRow {
		return eventmodel.SessionRow{SessionID: id, Closed: closed, ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: project}}}
	}
	rows := func(list ...eventmodel.SessionRow) projectSessions {
		m := appmocks.NewSessionLister(t)
		m.EXPECT().ListSessionsWith(mock.Anything, mock.Anything).Return(list, nil).Once()
		return projectSessions{list: m, settings: chosenOf(t)}
	}
	got, err := rows(row("s1", mine, false), row("s2", mine, true), row("s3", other, false)).OpenSessions(context.Background(), mine)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "s1", got[0].ID)

	_, err = rows(eventmodel.SessionRow{SessionID: "s1"}).OpenSessions(context.Background(), mine)
	require.Error(t, err)
}
