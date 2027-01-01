//go:build integration

package mg

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// MgSuite runs integration tests for the mg package against a real MongoDB
// instance managed via dockertest. Tests that need a session create their own
// using s.uri so they remain independent and isolated.
type MgSuite struct {
	suite.Suite
	uri string
}

// SetupSuite starts MongoDB without dockermongo: that imports this package
// (its SharedSession returns *mg.Session), so it would be an import cycle.
func (s *MgSuite) SetupSuite() {
	defer dockertool.Waited("mongo", utc.Now())
	pool, err := dockertest.NewPool("")
	s.Require().NoError(err)
	s.Require().NoError(dockertool.Answers(pool))
	resource, err := dockertool.Run(pool, "mongo", "7", "/data/db")
	s.Require().NoError(dockertool.Explain(pool, err))
	s.T().Cleanup(func() { _ = dockertool.Purge(pool, resource) })
	s.uri = "mongodb://127.0.0.1:" + resource.GetPort("27017/tcp") + "/?timeoutMS=15000" // as dockermongo does
	s.Require().NoError(dockertool.Explain(pool, pool.Retry(func() error {
		client, cerr := mongo.Connect(options.Client().ApplyURI(s.uri))
		if cerr != nil {
			return cerr
		}
		defer func() { _ = client.Disconnect(context.Background()) }()
		// Docker may lead the port to another MongoDB for a while.
		var info struct {
			System struct {
				Hostname string `bson:"hostname"`
			} `bson:"system"`
		}
		if cerr = client.Database("admin").RunCommand(context.Background(), bson.D{{Key: "hostInfo", Value: 1}}).Decode(&info); cerr != nil {
			return cerr
		}
		if want := resource.Container.Config.Hostname; info.System.Hostname != want {
			return fmt.Errorf("another server is there: %q, not %q", info.System.Hostname, want)
		}
		return nil
	})))
}

func TestMgSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dockertool.SkipIfUnavailable(t)
	suite.Run(t, new(MgSuite))
}

// --- Session tests ---

func (s *MgSuite) TestNewSessionBuilder() {
	ses := NewSessionBuilder(s.uri, "test_db")
	s.Require().NotNil(ses)
	s.Equal(s.uri, ses.dsn)
	s.Equal("test_db", ses.dbName)
	s.Equal("mg-client", ses.appName)
	s.Equal(time.Second, ses.connectTimeout)
}

func (s *MgSuite) TestSession_WithAppName() {
	ses := NewSessionBuilder(s.uri, "db").WithAppName("my-app")
	s.Equal("my-app", ses.appName)
}

func (s *MgSuite) TestSession_WithConnectTimeout() {
	ses := NewSessionBuilder(s.uri, "db").WithConnectTimeout(5 * time.Second)
	s.Equal(5*time.Second, ses.connectTimeout)
}

func (s *MgSuite) TestSession_WithLogger() {
	log := zaptest.NewLogger(s.T())
	ses := NewSessionBuilder(s.uri, "db").WithLogger(log)
	s.Equal(log, ses.log)
}

func (s *MgSuite) TestSession_SetDebug() {
	ses := NewSessionBuilder(s.uri, "db").SetDebug(true)
	s.True(ses.debug)
}

func (s *MgSuite) TestSession_Connect_Success() {
	ctx := context.Background()
	ses := NewSessionBuilder(s.uri, "test_connect")

	err := ses.Connect(ctx)
	s.Require().NoError(err)
	s.NotNil(ses.Client())

	_ = ses.Client().Disconnect(ctx)
}

func (s *MgSuite) TestSession_Connect_WithDebug() {
	ctx := context.Background()
	log := zaptest.NewLogger(s.T())
	ses := NewSessionBuilder(s.uri, "test_debug").
		SetDebug(true).
		WithLogger(log)

	err := ses.Connect(ctx)
	s.Require().NoError(err)

	// Verify debug mode works by running a command (it should log via the monitor).
	_ = ses.Collection("test").FindOne(ctx, bson.D{})

	_ = ses.Client().Disconnect(ctx)
}

func (s *MgSuite) TestSession_Connect_InvalidURI() {
	ctx := context.Background()
	ses := NewSessionBuilder("mongodb://invalid-host:99999", "db").
		WithConnectTimeout(500 * time.Millisecond)

	err := ses.Connect(ctx)
	s.Error(err)
	s.ErrorIs(err, ErrConnection)
}

func (s *MgSuite) TestSession_Collection() {
	ctx := context.Background()
	ses := NewSessionBuilder(s.uri, "test_collection_db")
	s.Require().NoError(ses.Connect(ctx))
	defer func() { _ = ses.Client().Disconnect(ctx) }()

	coll := ses.Collection("my_coll")
	s.Require().NotNil(coll)
	s.Equal("my_coll", coll.Name())
}

func (s *MgSuite) TestNewSessionFromClient() {
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(s.uri))
	s.Require().NoError(err)
	defer func() { _ = client.Disconnect(ctx) }()

	ses := NewSessionFromClient(client, "from_client_db")
	s.Require().NotNil(ses)
	s.Equal(client, ses.Client())

	coll := ses.Collection("test")
	s.Equal("test", coll.Name())
}

// --- MultiSession tests ---

func (s *MgSuite) TestMultiSession_InitAndGet() {
	ms := NewMultiSession()
	ms.Init("primary", s.uri, "db1")

	ses := ms.Get("primary")
	s.Require().NotNil(ses)
	s.Equal("db1", ses.dbName)

	// Non-existent key returns nil.
	s.Nil(ms.Get("nonexistent"))
}

func (s *MgSuite) TestMultiSession_NewWithParams() {
	ms := NewMultiSession(
		Params{Namespace: "a", DSN: s.uri, DBName: "db_a"},
		Params{Namespace: "b", DSN: s.uri, DBName: "db_b"},
	)

	s.Require().NotNil(ms.Get("a"))
	s.Require().NotNil(ms.Get("b"))
	s.Equal("db_a", ms.Get("a").dbName)
	s.Equal("db_b", ms.Get("b").dbName)
}

func (s *MgSuite) TestMultiSession_ConnectAll() {
	ctx := context.Background()
	ms := NewMultiSession(
		Params{Namespace: "x", DSN: s.uri, DBName: "db_x"},
		Params{Namespace: "y", DSN: s.uri, DBName: "db_y"},
	)

	result, err := ms.ConnectAll(ctx)
	s.Require().NoError(err)
	s.Equal(ms, result)

	s.Require().NoError(ms.Get("x").Client().Ping(ctx, nil))
	s.Require().NoError(ms.Get("y").Client().Ping(ctx, nil))

	ms.DisconnectAll(ctx)
}

func (s *MgSuite) TestMultiSession_ConnectAll_FailsOnBadDSN() {
	ctx := context.Background()
	ms := NewMultiSession(
		Params{Namespace: "good", DSN: s.uri, DBName: "db_good"},
		Params{Namespace: "bad", DSN: "mongodb://invalid-host:99999", DBName: "db_bad"},
	)
	ms.WithConnectTimeout(500 * time.Millisecond)

	_, err := ms.ConnectAll(ctx)
	s.Error(err)
}

func (s *MgSuite) TestMultiSession_WithAppName() {
	ms := NewMultiSession(
		Params{Namespace: "s1", DSN: s.uri, DBName: "db1"},
	)
	result := ms.WithAppName("test-app")
	s.Equal(ms, result)
	s.Equal("test-app", ms.Get("s1").appName)
}

func (s *MgSuite) TestMultiSession_WithConnectTimeout() {
	ms := NewMultiSession(
		Params{Namespace: "s1", DSN: s.uri, DBName: "db1"},
	)
	result := ms.WithConnectTimeout(3 * time.Second)
	s.Equal(ms, result)
	s.Equal(3*time.Second, ms.Get("s1").connectTimeout)
}

func (s *MgSuite) TestMultiSession_DisconnectAll_NilSession() {
	ctx := context.Background()
	ms := NewMultiSession()
	ms.Init("empty", s.uri, "db")
	// Don't connect — client is nil. DisconnectAll should not panic.
	ms.DisconnectAll(ctx)
}

// --- EnsureIndexes integration tests ---

func (s *MgSuite) TestEnsureIndexes_CreatesIndexes() {
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(s.uri))
	s.Require().NoError(err)
	defer func() { _ = client.Disconnect(ctx) }()

	coll := client.Database("test_ensure_idx").Collection("items")

	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "name", Value: 1}}},
		{Keys: bson.D{{Key: "email", Value: 1}}, Options: options.Index().SetUnique(true)},
	}

	names, err := EnsureIndexes(ctx, coll, indexes)
	s.NoError(err)
	s.Len(names, 2)
}

func (s *MgSuite) TestEnsureIndexes_IdempotentOnSameSpec() {
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(s.uri))
	s.Require().NoError(err)
	defer func() { _ = client.Disconnect(ctx) }()

	coll := client.Database("test_ensure_idempotent").Collection("items")

	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "status", Value: 1}}},
	}

	// Call twice — second call should succeed without errors (idempotent).
	_, err = EnsureIndexes(ctx, coll, indexes)
	s.Require().NoError(err)

	names, err := EnsureIndexes(ctx, coll, indexes)
	s.NoError(err)
	s.Len(names, 1)
}

// A definition that changed under the same name replaces the stored index and
// leaves the others alone. The old one looks like a real one: unique, partial.
func (s *MgSuite) TestEnsureIndexes_ReplacesAChangedDefinition() {
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(s.uri))
	s.Require().NoError(err)
	defer func() { _ = client.Disconnect(ctx) }()
	coll := client.Database("test_ensure_changed").Collection("items")
	live := func(keys bson.D) mongo.IndexModel {
		return mongo.IndexModel{Keys: keys, Options: options.Index().SetName("one_live").SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: "live", Value: true}})}
	}
	_, err = coll.Indexes().CreateMany(ctx, []mongo.IndexModel{live(bson.D{{Key: "taskID", Value: 1}}), {Keys: bson.D{{Key: "other", Value: 1}}}})
	s.Require().NoError(err)

	_, err = EnsureIndexes(ctx, coll, []mongo.IndexModel{live(bson.D{{Key: "taskID", Value: 1}, {Key: "lane", Value: 1}})})
	s.Require().NoError(err)
	specs, err := coll.Indexes().ListSpecifications(ctx)
	s.Require().NoError(err)
	keys := map[string]string{}
	for _, spec := range specs {
		keys[spec.Name] = spec.KeysDocument.String()
	}
	s.Contains(keys["one_live"], "lane")
	s.Contains(keys, "other_1", "an index of somebody else stays")
}
