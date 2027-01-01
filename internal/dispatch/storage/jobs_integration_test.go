//go:build integration

package storage_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/dispatch"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type jobStarter struct {
	client.Client
	err  error
	args []interface{}
}

//nolint:gocritic // ExecuteWorkflow implements the SDK signature.
func (s *jobStarter) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ interface{}, args ...interface{}) (client.WorkflowRun, error) {
	s.args = args
	return nil, s.err
}

func TestDispatchJobsScopeExpiryAndStartCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	mongo := dockermongo.OwnDatabase(t)
	stored := mongo.Collection("session_dispatches")
	start := &jobStarter{}
	j := dispatch.NewJobs(mongo, start, "test")
	person := func(tid, uid string) context.Context {
		return actor.WithPerson(actor.Set(tenant.Set(ctx, tid), actor.Actor{ID: uid, Type: actor.TypeUser}), uid)
	}
	owner := person("a", "alice")
	job, err := j.Start(owner, "check the tests", bson.NilObjectID)
	require.NoError(t, err)
	require.Equal(t, "alice", start.args[0].(dispatch.Input).Person, "whose sessions it may write to")
	found, err := j.Status(owner, job.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, dispatch.Pending, found.State)
	for _, other := range []context.Context{person("a", "bob"), person("b", "alice"), tenant.Set(ctx, "a"), ctx} {
		_, lookupErr := j.Status(other, job.ID.Hex())
		require.Equal(t, http.StatusNotFound, errx.HTTPStatus(lookupErr))
	}
	_, err = j.Start(tenant.Set(ctx, "a"), "check the tests", bson.NilObjectID)
	require.ErrorContains(t, err, "authenticated caller")
	_, err = stored.UpdateOne(ctx, bson.M{"_id": job.ID}, bson.M{"$set": bson.M{"submittedAt": utc.Now().Add(-time.Hour)}})
	require.NoError(t, err)
	found, err = j.Status(owner, job.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, dispatch.Failed, found.State)
	require.Contains(t, found.Result.Reply, "expired")

	start.err = errors.New("temporal unavailable")
	_, err = j.Start(owner, "check the tests again", bson.NilObjectID)
	require.ErrorIs(t, err, start.err)
	count, err := stored.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
