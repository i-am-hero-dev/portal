//go:build integration

package mg

import (
	"context"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap/zaptest"

)

// MgSuite runs integration tests for the mg package against a real MongoDB
// instance managed via dockertest. Tests that need a session create their own
// using s.uri so they remain independent and isolated.
type MgSuite struct {
	suite.Suite
	pool     *dockertest.Pool
	resource *dockertest.Resource
	uri      string
}

// SetupSuite starts MongoDB with dockertest directly: dockermongo imports
// this package (its SharedSession returns *mg.Session), so using it here
// would be an import cycle.
func (s *MgSuite) SetupSuite() {
	pool, err := dockertest.NewPool("")
	s.Require().NoError(err)
	resource, err := pool.Run("mongo", "7", nil)
	s.Require().NoError(err)
	s.pool, s.resource = pool, resource
	s.uri = "mongodb://localhost:" + resource.GetPort("27017/tcp")
	s.Require().NoError(pool.Retry(func() error {
		client, cerr := mongo.Connect(options.Client().ApplyURI(s.uri))
		if cerr != nil {
			return cerr
		}
		defer func() { _ = client.Disconnect(context.Background()) }()
		return client.Ping(context.Background(), nil)
	}))
}

func (s *MgSuite) TearDownSuite() {
	if s.pool != nil && s.resource != nil {
		_ = s.pool.Purge(s.resource)
	}
}

func TestMgSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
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
