package apps

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// The file routes ask the services, which hide a task or project outside the token's areas:
// its files answer 404 like the task itself.
func TestFileOwners_AHiddenTaskIsNotFound(t *testing.T) {
	tasks, projects := taskmocks.NewService(t), projectmocks.NewService(t)
	seen, project := bson.NewObjectID().Hex(), bson.NewObjectID()
	tasks.EXPECT().GetByID(mock.Anything, seen).Return(&taskmodel.Task{ProjectID: project}, nil)
	tasks.EXPECT().GetByID(mock.Anything, "hidden").Return(nil, errx.NotFound("task not found"))
	projects.EXPECT().GetByID(mock.Anything, seen).Return(&projectmodel.Project{}, nil)
	projects.EXPECT().GetByID(mock.Anything, "hidden").Return(nil, errx.NotFound("project not found"))
	taskOf, projectOf := fileOwners(tasks, projects)

	got, err := taskOf(t.Context(), seen)
	require.NoError(t, err)
	assert.Equal(t, project, got)
	_, err = taskOf(t.Context(), "hidden")
	assert.Equal(t, http.StatusNotFound, errx.HTTPStatus(err))
	require.NoError(t, projectOf(t.Context(), seen))
	assert.Equal(t, http.StatusNotFound, errx.HTTPStatus(projectOf(t.Context(), "hidden")))
}
