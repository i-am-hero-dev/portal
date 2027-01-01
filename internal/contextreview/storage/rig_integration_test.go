//go:build integration

package storage_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"iamhero.dev/internal/contextreview"
	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The package has one database; each test is a tenant of its own.
func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// env is a reviewer on the database of the package, for a tenant of its own.
type env struct {
	ctx             context.Context
	tenant          string
	contexts, inbox *mongo.Collection
	r               *contextreview.Reviewer
	published       *eventmocks.Publisher
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ses := dockermongo.PackageDatabase(t)
	e := &env{ctx: context.Background(), tenant: "tenant-" + bson.NewObjectID().Hex(), contexts: ses.Collection("contexts"),
		inbox: ses.Collection("thoughts"), published: eventmocks.NewPublisher(t)}
	e.r = &contextreview.Reviewer{Contexts: e.contexts, Thoughts: e.inbox, Publisher: e.published, Log: zap.NewNop()}
	t.Cleanup(func() {
		_, err := e.contexts.DeleteMany(e.ctx, bson.M{"tenantID": e.tenant})
		require.NoError(t, err)
	})
	return e
}

func (e *env) add(t *testing.T, name, description string, more ...bson.E) {
	t.Helper()
	d := append(bson.D{{Key: "tenantID", Value: e.tenant}, {Key: "name", Value: name}, {Key: "description", Value: description}}, more...)
	_, err := e.contexts.InsertOne(e.ctx, d)
	require.NoError(t, err)
}

func (e *env) row(t *testing.T, name string) bson.M {
	t.Helper()
	var out bson.M
	require.NoError(t, e.contexts.FindOne(e.ctx, bson.M{"tenantID": e.tenant, "name": name}).Decode(&out))
	return out
}

func (e *env) items(t *testing.T) int64 {
	t.Helper()
	n, err := e.inbox.CountDocuments(e.ctx, bson.M{"tenantID": e.tenant})
	require.NoError(t, err)
	return n
}

func (e *env) announces() {
	e.published.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Once()
}

// pending is what the sweep picks up. It reads the rows of all tenants, so each test takes
// its own away at the end.
func (e *env) pending(t *testing.T) []contextreview.Input {
	t.Helper()
	list, err := e.r.Unchecked(e.ctx)
	require.NoError(t, err)
	return list
}
