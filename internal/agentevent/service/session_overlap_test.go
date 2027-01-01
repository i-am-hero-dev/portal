package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// together answers no read before all the expected ones have begun.
type together struct {
	agentevent.RecentSessionStorage
	agentevent.BoardStorage
	all *sync.WaitGroup
}

func (m together) meet() error {
	m.all.Done()
	done := make(chan struct{})
	go func() { m.all.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("a read waited for another one")
	}
}

func (m together) RecentSessions(context.Context, time.Time, int) ([]model.Session, error) {
	return []model.Session{{SessionID: "s"}}, m.meet()
}

func (m together) FindSession(context.Context, string) (*model.Session, error) {
	return &model.Session{SessionID: "s"}, m.meet()
}
func (m together) StuckLimits(context.Context) (func(string) time.Duration, error) {
	return func(string) time.Duration { return time.Hour }, m.meet()
}
func (m together) RunnersSeen(context.Context) (map[string]time.Time, error) { return nil, m.meet() }
func (m together) ListRoutes(context.Context) ([]model.Route, error)         { return nil, m.meet() }
func (m together) SessionRoles(context.Context) (model.Roles, error)         { return nil, m.meet() }
func (m together) ProjectKeys(context.Context) (map[bson.ObjectID]string, error) {
	return nil, m.meet()
}
func (m together) SessionEvents(context.Context, string, int) ([]model.Event, error) {
	return nil, m.meet()
}

func (m together) RecentHosted(context.Context, string, time.Time, time.Time, int64) ([]*runnermodel.Run, error) {
	return nil, m.meet()
}

func (m together) Get(context.Context, string, bson.ObjectID) (*runnermodel.Run, error) {
	return &runnermodel.Run{OwnerID: "alice", TenantID: "alice", KeeperSession: true}, m.meet()
}

func (m together) RecentCalls(context.Context, bson.ObjectID, int) ([]runnermodel.SessionEvent, error) {
	return nil, m.meet()
}

// strips needs the ids of the sessions on the list, but not in the details.
type strips struct {
	together
	waits bool
}

func (s strips) ActivityOf(context.Context, []string, time.Time) (map[string]model.ActivityStrip, error) {
	if s.waits {
		return nil, s.meet()
	}
	return nil, nil
}

// What does not depend on another read of the page is read at the same time.
func TestSessionBoard_ReadsAtTheSameTime(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	board := func(t *testing.T, reads int, details bool) *service.SessionBoard {
		t.Helper()
		m := together{all: &sync.WaitGroup{}}
		m.all.Add(reads)
		list, err := service.NewSessionList(m, nil)
		require.NoError(t, err)
		list = list.WithLimits(m).WithMachines(m).WithProjects(m, zap.NewNop())
		return &service.SessionBoard{List: list, Store: strips{m, details}, Roles: m, Keys: m, Runs: m, Calls: m}
	}
	t.Run("the list", func(t *testing.T) {
		_, err := board(t, 7, false).Board(ctx, "")
		require.NoError(t, err)
	})
	t.Run("an opened session", func(t *testing.T) {
		_, _, err := board(t, 8, true).Session(ctx, "s")
		require.NoError(t, err)
	})
	t.Run("an opened run", func(t *testing.T) {
		_, _, err := board(t, 2, true).HostedRun(ctx, bson.NewObjectID())
		require.NoError(t, err)
	})
}
