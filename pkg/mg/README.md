# MongoDB Sessions Manager (pkg/mg)

A comprehensive MongoDB connection and session management package for Go applications. This package provides a clean API for managing single and multiple MongoDB connections with support for configuration, error handling, and connection pooling.

## Features

- **Single Session Management**: Simple MongoDB connection management with fluent configuration
- **Multi-Session Support**: Manage multiple MongoDB connections with thread-safe operations
- **Connection Pooling**: Built on top of the official MongoDB Go driver
- **Error Handling**: Specialized error types and utilities for common MongoDB scenarios
- **Debug Support**: Optional query monitoring for development
- **Timeout Configuration**: Configurable connection timeouts
- **Thread Safety**: Safe for concurrent use

## Installation

```bash
go get github.com/your-org/Words-Platform-Backend/pkg/mg
```

## Dependencies

This package requires:
- `go.mongodb.org/mongo-driver/mongo`
- `github.com/pkg/errors`

## Quick Start

### Single Session

```go
package main

import (
    "context"
    "log"
    "time"
    
    "github.com/your-org/Words-Platform-Backend/pkg/mg"
)

func main() {
    ctx := context.Background()
    
    // Create and configure session
    session := mg.NewSessionBuilder("mongodb://localhost:27017", "mydb").
        WithAppName("my-app").
        WithConnectTimeout(5 * time.Second).
        SetDebug(true)
    
    // Connect to MongoDB
    if err := session.Connect(ctx); err != nil {
        log.Fatal(err)
    }
    
    // Get collection and perform operations
    collection := session.Collection("users")
    // ... use collection for CRUD operations
}
```

### Multiple Sessions

```go
package main

import (
    "context"
    "log"
    "time"
    
    "github.com/your-org/Words-Platform-Backend/pkg/mg"
)

func main() {
    ctx := context.Background()
    
    // Create multi-session manager
    multiSession := mg.NewMultiSession(
        mg.Params{Namespace: "main", DSN: "mongodb://localhost:27017", DBName: "maindb"},
        mg.Params{Namespace: "analytics", DSN: "mongodb://analytics:27017", DBName: "analyticsdb"},
        mg.Params{Namespace: "cache", DSN: "mongodb://cache:27017", DBName: "cachedb"},
    )
    
    // Configure all sessions
    multiSession.WithAppName("multi-service").WithConnectTimeout(10 * time.Second)
    
    // Connect to all databases
    if _, err := multiSession.ConnectAll(ctx); err != nil {
        log.Fatal(err)
    }
    
    // Use specific sessions
    mainCollection := multiSession.Get("main").Collection("users")
    analyticsCollection := multiSession.Get("analytics").Collection("events")
    
    // ... perform operations
    
    // Cleanup
    multiSession.DisconnectAll(ctx)
}
```

## API Reference

### Session

The `Session` struct manages a single MongoDB connection.

#### Constructor

```go
func NewSessionBuilder(dsn, dbName string) *Session
```

Creates a new session builder with the specified DSN and database name.

**Parameters:**
- `dsn`: MongoDB connection string (e.g., "mongodb://localhost:27017")
- `dbName`: Database name to connect to

**Returns:** A new `*Session` instance for configuration

#### Configuration Methods

All configuration methods return `*Session` for method chaining.

```go
func (s *Session) WithAppName(appName string) *Session
```
Sets the application name for MongoDB connection metadata.

```go
func (s *Session) WithConnectTimeout(timeout time.Duration) *Session
```
Sets the connection timeout. Default is 1 second.

```go
func (s *Session) SetDebug(enabled bool) *Session
```
Enables/disables debug mode which logs all MongoDB commands.

#### Connection Methods

```go
func (s *Session) Connect(ctx context.Context) error
```
Establishes connection to MongoDB and verifies it with a ping.

**Parameters:**
- `ctx`: Context for connection timeout and cancellation

**Returns:** `error` if connection fails

```go
func (s *Session) Collection(name string, opts ...*options.CollectionOptions) *mongo.Collection
```
Returns a MongoDB collection instance.

**Parameters:**
- `name`: Collection name
- `opts`: Optional collection options

**Returns:** `*mongo.Collection` for database operations

```go
func (s *Session) Client() *mongo.Client
```
Returns the underlying MongoDB client for advanced operations.

### MultiSession

The `MultiSession` struct manages multiple MongoDB connections with thread safety.

#### Constructor

```go
func NewMultiSession(opts ...Params) *MultiSession
```

Creates a new multi-session manager.

**Parameters:**
- `opts`: Variable number of `Params` structs defining each connection

```go
type Params struct {
    Namespace string // Unique identifier for the session
    DSN       string // MongoDB connection string
    DBName    string // Database name
}
```

#### Methods

```go
func (m *MultiSession) Get(key string) *Session
```
Retrieves a session by namespace. Thread-safe.

```go
func (m *MultiSession) Init(key string, dsn string, dbName string)
```
Adds a new session to the manager. Thread-safe.

```go
func (m *MultiSession) ConnectAll(ctx context.Context) (*MultiSession, error)
```
Connects to all registered sessions.

```go
func (m *MultiSession) DisconnectAll(ctx context.Context)
```
Disconnects all sessions. Logs errors but doesn't return them.

```go
func (m *MultiSession) WithAppName(appName string) *MultiSession
func (m *MultiSession) WithConnectTimeout(timeout time.Duration) *MultiSession
```
Applies configuration to all managed sessions.

### Error Handling

The package provides specialized error types and utilities:

```go
var (
    ErrConnection = errors.New("mongo: failed to connect")
    ErrConflict   = errors.New("mongo: conflict")
)
```

```go
func WrapError(source error) error
```
Converts MongoDB WriteExceptions with duplicate key errors (code 11000) to `ErrConflict`.

### Utility Functions

```go
func DefaultFindOptions() *options.FindOptions
```
Returns default find options with a 5-second timeout.

## Usage Patterns

### Integration Tests

Common pattern in integration tests:

```go
//go:build integration

func (s *TestSuite) SetupSuite() {
    // Setup MongoDB container
    s.ses = mg.NewSessionBuilder(s.mongoContainer.DSN(), "test_db")
    err := s.ses.Connect(context.Background())
    s.NoError(err)
}
```

### Production Services

```go
type Service struct {
    mainDB      *mg.Session
    analyticsDB *mg.Session
}

func NewService(ctx context.Context) (*Service, error) {
    multiSession := mg.NewMultiSession(
        mg.Params{Namespace: "main", DSN: os.Getenv("MAIN_DB_DSN"), DBName: "production"},
        mg.Params{Namespace: "analytics", DSN: os.Getenv("ANALYTICS_DSN"), DBName: "analytics"},
    )
    
    multiSession.WithAppName("my-service").WithConnectTimeout(10 * time.Second)
    
    if _, err := multiSession.ConnectAll(ctx); err != nil {
        return nil, err
    }
    
    return &Service{
        mainDB:      multiSession.Get("main"),
        analyticsDB: multiSession.Get("analytics"),
    }, nil
}
```

### Error Handling Pattern

```go
import "github.com/your-org/Words-Platform-Backend/pkg/mg"

func insertUser(collection *mongo.Collection, user User) error {
    _, err := collection.InsertOne(ctx, user)
    if err != nil {
        err = mg.WrapError(err)
        if errors.Is(err, mg.ErrConflict) {
            // Handle duplicate user
            return fmt.Errorf("user already exists: %w", err)
        }
        return fmt.Errorf("failed to insert user: %w", err)
    }
    return nil
}
```

## Configuration Options

### Connection String Examples

```go
// Local MongoDB
"mongodb://localhost:27017"

// MongoDB with authentication
"mongodb://username:password@localhost:27017"

// MongoDB Atlas
"mongodb+srv://username:password@cluster.mongodb.net"

// Replica Set
"mongodb://host1:27017,host2:27017,host3:27017/?replicaSet=myReplicaSet"
```

### Timeout Configuration

```go
session := mg.NewSessionBuilder(dsn, dbName).
    WithConnectTimeout(30 * time.Second)  // 30 second connection timeout
```

### Debug Mode

```go
session := mg.NewSessionBuilder(dsn, dbName).
    SetDebug(true)  // Enable query logging
```

## Best Practices

1. **Always use context**: Pass context to Connect methods for proper timeout and cancellation handling
2. **Configure timeouts**: Set appropriate connection timeouts based on your environment
3. **Handle errors properly**: Use `WrapError()` to get semantic error types
4. **Use MultiSession for multiple databases**: More efficient than managing separate sessions
5. **Clean up connections**: Call `DisconnectAll()` or disconnect individual clients when done
6. **App naming**: Use descriptive app names for MongoDB connection metadata

## Thread Safety

- `Session` methods are safe for concurrent read operations after connection
- `MultiSession` uses read-write mutexes for thread-safe operations
- All getter methods (`Get`, `Client`, `Collection`) are safe for concurrent use

## Testing

The package includes comprehensive tests:

```bash
# Run unit tests
go test ./pkg/mg -tags=manual_test

# Run integration tests (requires Docker)
go test ./pkg/mg -tags=integration
```

## Examples in Codebase

This package is extensively used throughout the Words Platform Backend:
- Integration tests: 70+ test files use it for MongoDB setup
- Production services: Used in courses, payments, identity, tutors modules
- Scripts: Database migration and maintenance scripts

## Contributing

When contributing to this package:

1. Maintain backward compatibility
2. Add tests for new functionality
3. Follow the existing error handling patterns
4. Update this documentation

## License

This package is part of the Words Platform Backend project.
