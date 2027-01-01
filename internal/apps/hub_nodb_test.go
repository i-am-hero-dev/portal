package apps

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/description"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/mnet"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/xoptions"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// The wiring of the hub takes a database session and prepares indexes with it.
// Its tests give it the driver's own mock deployment: no server, and every
// command is answered "done, nothing found".

// noDatabaseAnswers is more than one boot of the hub asks for.
const noDatabaseAnswers = 1000

func nothingFound() bson.D {
	return bson.D{
		{Key: "ok", Value: 1},
		{Key: "cursor", Value: bson.D{{Key: "id", Value: int64(0)}, {Key: "ns", Value: "test.test"}, {Key: "firstBatch", Value: bson.A{}}}},
		{Key: "value", Value: nil},
		{Key: "n", Value: 0},
		{Key: "nModified", Value: 0},
	}
}

// noDatabase is a session on the mock deployment, which is returned for a test that queues
// an answer of its own. A command that is neither one of the start nor one of more fails
// the test, so a new read or write of the wiring is seen.
func noDatabase(t *testing.T, more ...string) (*mg.Session, *drivertest.MockDeployment) {
	t.Helper()
	answers := make([]bson.D, noDatabaseAnswers)
	for i := range answers {
		answers[i] = nothingFound()
	}
	mock := drivertest.NewMockDeployment(answers...)
	opts := options.Client().SetMonitor(onlyCommands(t, append(more, startCommands...)))
	require.NoError(t, xoptions.SetInternalClientOptions(opts, "deployment", driver.Deployment(oneAtATime{mock, &sync.Mutex{}})))
	client, err := mongo.Connect(opts)
	require.NoError(t, err)
	return mg.NewSessionFromClient(client, "test"), mock
}

// startCommands are what the hub sends while it starts: a command alone, or with the
// collection it may touch.
var startCommands = []string{
	"createIndexes", "dropIndexes", "endSessions",
	"update verify_templates", "find agent_runs", "find tasks", "find task_deliveries",
}

func onlyCommands(t *testing.T, allowed []string) *event.CommandMonitor {
	var over sync.Mutex // a reader of the hub can outlive the test, which hears nothing then
	ended := false
	t.Cleanup(func() {
		over.Lock()
		defer over.Unlock()
		ended = true
	})
	return &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		over.Lock()
		defer over.Unlock()
		on, _ := e.Command.Lookup(e.CommandName).StringValueOK()
		if !ended && !slices.Contains(allowed, e.CommandName) && !slices.Contains(allowed, e.CommandName+" "+on) {
			t.Errorf("the wiring sent an unexpected command: %s", e.Command)
		}
	}}
}

// oneAtATime lets the goroutines of the hub share the mock, whose queue of
// answers has no lock of its own.
type oneAtATime struct {
	*drivertest.MockDeployment
	mu *sync.Mutex
}

func (d oneAtATime) SelectServer(context.Context, description.ServerSelector) (driver.Server, error) {
	return d, nil
}

func (d oneAtATime) Connection(ctx context.Context) (*mnet.Connection, error) {
	conn, err := d.MockDeployment.Connection(ctx)
	if err != nil {
		return nil, err
	}
	conn.ReadWriteCloser = lockedConn{conn.ReadWriteCloser, d.mu}
	return conn, nil
}

type lockedConn struct {
	mnet.ReadWriteCloser
	mu *sync.Mutex
}

func (c lockedConn) Read(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ReadWriteCloser.Read(ctx)
}

// inTenant matches the context of a call that is made for this tenant.
func inTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}
