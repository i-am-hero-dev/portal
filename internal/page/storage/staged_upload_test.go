//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/objectjob"
	jobmocks "iamhero.dev/internal/objectjob/mocks"
	"iamhero.dev/internal/page"
	wmocks "iamhero.dev/pkg/temporaltest/mocks"
)

// newStagedJobs keeps in last the direct upload that was started last.
func newStagedJobs(t *testing.T, last *objectjob.StagedInput) *jobmocks.StagedUploads {
	t.Helper()
	jobs := jobmocks.NewStagedUploads(t)
	jobs.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, in objectjob.StagedInput) error {
			*last = in
			return nil
		}).Maybe()
	jobs.EXPECT().Complete(mock.Anything, mock.Anything).Return(nil).Maybe()
	return jobs
}

// stagingWorker takes the activities of the direct uploads into a test environment.
func stagingWorker(t *testing.T, env *testsuite.TestActivityEnvironment) *wmocks.Worker {
	t.Helper()
	w := wmocks.NewWorker(t)
	w.EXPECT().RegisterWorkflowWithOptions(mock.Anything, mock.Anything).Return()
	w.EXPECT().RegisterActivityWithOptions(mock.Anything, mock.Anything).Run(env.RegisterActivityWithOptions).Return()
	return w
}

func TestDirectPageUpload_PublishesAndReplacesInWorker(t *testing.T) {
	t.Parallel()
	store, blobs := newStageStore(t)
	s := newSvc(t)
	s.use(page.NewR2Blobs(store))
	var started objectjob.StagedInput
	s.WithDirectUploads(newStagedJobs(t, &started))
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	page.RegisterDirectUploads(stagingWorker(t, env), s.Service)
	app := errorApp()
	page.NewHandler(s.Service, nil, testPagesOrigin).RegisterPublicRoutes(app)
	prepare := func(token string, size int) {
		t.Helper()
		st, _ := call(t, app, http.MethodPost, "/page-uploads/"+token+"/prepare", fmt.Sprintf(`{"name":"a.html","size":%d}`, size))
		require.Equal(t, http.StatusOK, st)
	}
	verify := func() {
		t.Helper()
		_, err := env.ExecuteActivity("pages.verify_staged", started)
		require.NoError(t, err)
	}
	ctx := ctxFor("page-direct")
	task := bson.NewObjectID()
	token, _, err := s.NewUploadLink(ctx, task, "HERO-1", "original")
	require.NoError(t, err)

	content := []byte("<html><body>first</body></html>")
	prepare(token, len(content))
	require.Zero(t, blobs.puts)
	blobs.data[objectjob.Key(stageKind, started.LinkID)] = content
	verify()
	first, err := s.Get(ctx, started.LinkID.Hex())
	require.NoError(t, err)
	require.Equal(t, 1, first.Version)

	token, _, err = s.NewReplaceLink(ctx, first, "")
	require.NoError(t, err)
	content = []byte("<html><body>second</body></html>")
	prepare(token, len(content))
	require.Equal(t, 1, blobs.puts)
	blobs.data[objectjob.Key(stageKind, started.LinkID)] = content
	verify()
	verify()
	p, err := s.Get(ctx, first.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, 2, p.Version)
	require.Equal(t, first.Slug, p.Slug)
	require.Equal(t, 2, blobs.puts)
}
