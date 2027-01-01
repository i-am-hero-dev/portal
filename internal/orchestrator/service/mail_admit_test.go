package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	msgmocks "iamhero.dev/internal/agentmsg/mocks"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/task/followup"
)

// admitting is a service that only Tell is called of, with the lock of the hub. Its letters
// are what the store was given. With then, set is read once and then is what comes after.
func admitting(t *testing.T, server *miniredis.Miniredis, set *model.Settings, waiting int, then ...*model.Settings) (*Service, *[]model.Event) {
	long := strings.Repeat("a", orchestrator.MaxLetter-10)
	var mu sync.Mutex
	var letters []model.Event
	for n := range waiting {
		letters = append(letters, message(n, time.Now(), long))
	}
	store, events, mail := mocks.NewStore(t), mocks.NewEvents(t), msgmocks.NewStorage(t)
	for _, later := range then {
		store.EXPECT().Get(mock.Anything, set.ProjectID).Return(set, nil).Once()
		set = later
	}
	store.EXPECT().Get(mock.Anything, set.ProjectID).Return(set, nil)
	store.EXPECT().OwnRuns(mock.Anything, set.ProjectID, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().Carriers(mock.Anything, set.ProjectID, mock.Anything).Return(nil, nil).Maybe()
	events.EXPECT().Letters(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *orchestrator.EventQuery) ([]model.Event, error) {
		mu.Lock()
		read := append([]model.Event(nil), letters...)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond) // the other send reads now, unless it has to wait
		return read, nil
	}).Maybe()
	mail.EXPECT().Insert(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, m *agentmsg.Message) error {
		mu.Lock()
		defer mu.Unlock()
		letters = append(letters, letter(m))
		return nil
	}).Maybe()
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { assert.NoError(t, rdb.Close()) })
	s, err := New(&Config{
		Store: store, Facts: mocks.NewRunFacts(t), Events: events, Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t),
		Mail: mail, Logger: zap.NewNop(), Admit: followup.NewNamedLock(rdb, zap.NewNop(), "test:", "send it again"),
	})
	require.NoError(t, err)
	return s, &letters
}

func TestSendToOrchestrator_TwoAtOnceKeepTheBound(t *testing.T) {
	set := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true, OnAt: time.Now().Add(-time.Hour)}
	s, letters := admitting(t, miniredis.RunT(t), set, 2) // room for one more
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: strings.Repeat("a", orchestrator.MaxLetter-10)})
			errs <- err
		}()
	}
	first, second := <-errs, <-errs
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorContains(t, second, "unread messages")
	assert.Len(t, *letters, 3)
}

func TestSendToOrchestrator_NoLockNoLetter(t *testing.T) {
	set := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true}
	server := miniredis.RunT(t)
	s, letters := admitting(t, server, set, 0)
	server.SetError("away")
	_, err := s.Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: "hello"})
	require.ErrorContains(t, err, "away")
	assert.Empty(t, *letters)
}
