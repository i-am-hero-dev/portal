//go:build integration

package event

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/dockertool/dockerredis"
)

// ReqReplySuite tests the RequestReplyBridge with real Redis Streams.
type ReqReplySuite struct {
	suite.Suite
	container *dockerredis.Container
	redisURI  string
}

func (s *ReqReplySuite) SetupSuite() {
	container, err := dockerredis.Start()
	s.Require().NoError(err)
	s.container = container
	s.redisURI = container.URI
}

func (s *ReqReplySuite) TearDownSuite() {
	if s.container != nil {
		_ = s.container.Stop()
	}
}

// newRedis creates a fresh Redis client to avoid Watermill Close() side effects.
func (s *ReqReplySuite) newRedis() *redis.Client {
	opts, err := redis.ParseURL(s.redisURI)
	s.Require().NoError(err)
	return redis.NewClient(opts)
}

// TestRequestReply_FullRoundTrip verifies the end-to-end flow:
// publish request → subscriber processes → publishes response → bridge routes back.
func (s *ReqReplySuite) TestRequestReply_FullRoundTrip() {
	log := zap.NewNop()
	rdb1 := s.newRedis()
	defer rdb1.Close()

	hubPub, err := NewWatermillPublisher(rdb1, log)
	s.Require().NoError(err)
	defer hubPub.Close()

	bridge := NewRequestReplyBridge(hubPub, log)

	// Responder side.
	rdb2 := s.newRedis()
	defer rdb2.Close()

	responderPub, err := NewWatermillPublisher(rdb2, log)
	s.Require().NoError(err)
	defer responderPub.Close()

	responderSub, err := NewWatermillSubscriber(rdb2, "test-responder-rt", log)
	s.Require().NoError(err)
	defer responderSub.Close()

	responderRouter, err := NewRouter(RouterConfig{Subscriber: responderSub, Logger: log})
	s.Require().NoError(err)

	responderRouter.Handle("test.rt.request", func(_ context.Context, evt *model.Event) error {
		var payload map[string]string
		_ = json.Unmarshal(evt.Data, &payload)
		respData, _ := json.Marshal(map[string]string{"echo": payload["query"]})
		envelope := &ReplyEnvelope{CorrelationID: evt.Meta.CorrelationID, Data: respData}
		respEvt, _ := model.NewEvent("test.rt.response", evt.TenantID, "responder", envelope)
		respEvt.Meta.CorrelationID = evt.Meta.CorrelationID
		return responderPub.Publish(context.Background(), respEvt)
	})

	// Bridge response handler.
	rdb3 := s.newRedis()
	defer rdb3.Close()

	bridgeSub, err := NewWatermillSubscriber(rdb3, "test-bridge-rt", log)
	s.Require().NoError(err)
	defer bridgeSub.Close()

	bridgeRouter, err := NewRouter(RouterConfig{Subscriber: bridgeSub, Logger: log})
	s.Require().NoError(err)
	bridgeRouter.Handle("test.rt.response", bridge.HandleResponse)

	s.Require().NoError(responderRouter.Start(context.Background()))
	defer responderRouter.Stop()
	s.Require().NoError(bridgeRouter.Start(context.Background()))
	defer bridgeRouter.Stop()

	time.Sleep(300 * time.Millisecond)

	reqEvt, err := model.NewEvent("test.rt.request", "tenant-1", "test", map[string]string{"query": "hello"})
	s.Require().NoError(err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	reply, err := bridge.Request(ctx, reqEvt)
	require.NoError(s.T(), err)
	assert.Equal(s.T(), reqEvt.Meta.CorrelationID, reply.CorrelationID)

	var data map[string]string
	require.NoError(s.T(), json.Unmarshal(reply.Data, &data))
	assert.Equal(s.T(), "hello", data["echo"])
}

// TestRequestReply_TimeoutWhenNoResponder verifies graceful timeout.
func (s *ReqReplySuite) TestRequestReply_TimeoutWhenNoResponder() {
	rdb := s.newRedis()
	defer rdb.Close()

	pub, err := NewWatermillPublisher(rdb, zap.NewNop())
	s.Require().NoError(err)
	defer pub.Close()

	bridge := NewRequestReplyBridge(pub, zap.NewNop())

	reqEvt, err := model.NewEvent("no.responder.topic", "tenant-1", "test", "data")
	s.Require().NoError(err)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	reply, err := bridge.Request(ctx, reqEvt)
	assert.Error(s.T(), err)
	assert.Nil(s.T(), reply)
	assert.Contains(s.T(), err.Error(), "timed out")
}

// TestRequestReply_MultipleRequests verifies concurrent requests are routed correctly.
func (s *ReqReplySuite) TestRequestReply_MultipleRequests() {
	log := zap.NewNop()

	rdb1 := s.newRedis()
	defer rdb1.Close()
	hubPub, err := NewWatermillPublisher(rdb1, log)
	s.Require().NoError(err)
	defer hubPub.Close()

	bridge := NewRequestReplyBridge(hubPub, log)

	// Responder.
	rdb2 := s.newRedis()
	defer rdb2.Close()
	responderPub, err := NewWatermillPublisher(rdb2, log)
	s.Require().NoError(err)
	defer responderPub.Close()

	responderSub, err := NewWatermillSubscriber(rdb2, "test-multi-resp", log)
	s.Require().NoError(err)
	defer responderSub.Close()

	responderRouter, err := NewRouter(RouterConfig{Subscriber: responderSub, Logger: log})
	s.Require().NoError(err)

	responderRouter.Handle("multi.req", func(_ context.Context, evt *model.Event) error {
		envelope := &ReplyEnvelope{CorrelationID: evt.Meta.CorrelationID, Data: evt.Data}
		respEvt, _ := model.NewEvent("multi.resp", evt.TenantID, "responder", envelope)
		respEvt.Meta.CorrelationID = evt.Meta.CorrelationID
		return responderPub.Publish(context.Background(), respEvt)
	})

	// Bridge.
	rdb3 := s.newRedis()
	defer rdb3.Close()
	bridgeSub, err := NewWatermillSubscriber(rdb3, "test-multi-bridge", log)
	s.Require().NoError(err)
	defer bridgeSub.Close()

	bridgeRouter, err := NewRouter(RouterConfig{Subscriber: bridgeSub, Logger: log})
	s.Require().NoError(err)
	bridgeRouter.Handle("multi.resp", bridge.HandleResponse)

	s.Require().NoError(responderRouter.Start(context.Background()))
	defer responderRouter.Stop()
	s.Require().NoError(bridgeRouter.Start(context.Background()))
	defer bridgeRouter.Stop()

	time.Sleep(300 * time.Millisecond)

	type result struct {
		correlationID string
		err           error
	}
	results := make(chan result, 3)

	for i := 0; i < 3; i++ {
		go func(idx int) {
			reqEvt, _ := model.NewEvent("multi.req", "tenant-1", "test",
				map[string]int{"idx": idx})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			reply, err := bridge.Request(ctx, reqEvt)
			if err != nil {
				results <- result{err: err}
				return
			}
			results <- result{correlationID: reply.CorrelationID}
		}(i)
	}

	seen := make(map[string]bool)
	for i := 0; i < 3; i++ {
		r := <-results
		require.NoError(s.T(), r.err, "request %d failed", i)
		assert.False(s.T(), seen[r.correlationID], "duplicate correlationID")
		seen[r.correlationID] = true
	}
}

func TestReqReplySuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ReqReplySuite))
}
