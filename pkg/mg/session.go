package mg

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.uber.org/zap"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// Session wraps a MongoDB client with connection configuration.
type Session struct {
	dsn            string
	appName        string
	dbName         string
	debug          bool
	log            *zap.Logger
	client         *mongo.Client
	connectTimeout time.Duration
}

// NewSessionBuilder creates a new Session with the given DSN and database name.
func NewSessionBuilder(dsn, dbName string) *Session {
	return &Session{
		dsn:            dsn,
		dbName:         dbName,
		appName:        "mg-client",
		log:            zap.NewNop(),
		connectTimeout: 1 * time.Second,
	}
}

// NewSessionFromClient creates a session from an existing MongoDB client and database name.
func NewSessionFromClient(client *mongo.Client, dbName string) *Session {
	return &Session{
		client: client,
		dbName: dbName,
	}
}

// WithAppName sets the application name for the MongoDB connection.
func (s *Session) WithAppName(appName string) *Session {
	s.appName = appName
	return s
}

// WithConnectTimeout sets how long Connect and every later operation may take
// (1 s by default). A timeoutMS in the DSN wins over it.
func (s *Session) WithConnectTimeout(timeout time.Duration) *Session {
	s.connectTimeout = timeout
	return s
}

// WithLogger sets the zap logger for debug output.
func (s *Session) WithLogger(log *zap.Logger) *Session {
	s.log = log
	return s
}

// SetDebug enables or disables debug logging for MongoDB commands.
func (s *Session) SetDebug(enabled bool) *Session {
	s.debug = enabled
	return s
}

// Connect inits a mongo client and verifies connection alive.
func (s *Session) Connect(ctx context.Context) error {
	opts := options.Client().ApplyURI(s.dsn)

	// The monitor always runs: it feeds the per-request query counts in the
	// access log (opstats.go). Debug mode adds a log line per command.
	var started func(context.Context, *event.CommandStartedEvent)
	if s.debug {
		debugLog := s.log
		started = func(_ context.Context, evt *event.CommandStartedEvent) {
			debugLog.Debug("mongodb command", zap.String("command", evt.Command.String()))
		}
	}
	opts = opts.SetMonitor(statsMonitor(started)).SetPoolMonitor(poolMonitor(s.log)).SetServerMonitor(serverMonitor(s.log))

	if s.appName != "" {
		opts = opts.SetAppName(s.appName)
	}

	timeout := s.timeout(opts.Timeout)
	opts.SetTimeout(timeout)

	var err error
	s.client, err = mongo.Connect(opts)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConnection, err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err = s.client.Ping(pingCtx, readpref.Primary()); err != nil {
		return fmt.Errorf("%w: %w", ErrConnection, err)
	}

	return nil
}

// timeout is the limit of one operation: the DSN's timeoutMS when it has one.
func (s *Session) timeout(dsn *time.Duration) time.Duration {
	if dsn != nil && *dsn > 0 {
		return *dsn
	}
	return s.connectTimeout
}

// Collection returns a handle to the named collection.
func (s *Session) Collection(name string) *mongo.Collection {
	return s.client.Database(s.dbName).Collection(name)
}

// Client returns the underlying MongoDB client.
func (s *Session) Client() *mongo.Client {
	return s.client
}
