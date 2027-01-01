//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	temporalmocks "go.temporal.io/sdk/mocks"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func newStore(t *testing.T) (*repofile.Store, *mg.Session) {
	t.Helper()
	ses := dockermongo.OwnDatabase(t)
	s := repofile.NewStore(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s, ses
}

func file(task bson.ObjectID, link string) *repofile.File {
	return &repofile.File{TaskID: task, Link: link, Blob: "b1", Path: link, Kind: repofile.KindImage, ContentType: "image/svg+xml", Size: 4}
}

// liveTask has the task there at every look, as the test keeps it.
func liveTask(t *testing.T, tk *model.Task) *mocks.Tasks {
	t.Helper()
	m := mocks.NewTasks(t)
	m.EXPECT().FindByID(mock.Anything, tk.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) { return tk, nil })
	return m
}

// noTemporal does meanwhile and then fails to start the workflow.
func noTemporal(t *testing.T, meanwhile func()) *temporalmocks.Client {
	t.Helper()
	tc := temporalmocks.NewClient(t)
	tc.On("SignalWithStartWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything,
		mock.Anything, mock.Anything, mock.Anything).Run(func(mock.Arguments) { meanwhile() }).Return(nil, errors.New("temporal is down"))
	return tc
}
