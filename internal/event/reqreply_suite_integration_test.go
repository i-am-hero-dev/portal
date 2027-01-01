//go:build integration

package event

import (
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/suite"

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

func TestReqReplySuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ReqReplySuite))
}
