package event_test

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/answerby"
)

// sent keeps the context of each command and sends none.
type sent struct{ limited, ended []bool }

func (s *sent) DialHook(next redis.DialHook) redis.DialHook { return next }

func (s *sent) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (s *sent) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, _ redis.Cmder) error {
		_, has := ctx.Deadline()
		s.limited, s.ended = append(s.limited, has), append(s.ended, ctx.Err() != nil)
		return nil
	}
}

// An event outlives its request, but not the deadline of a caller that waits by one.
func TestPublish_KeepsTheDeadlineOfACallerThatWaits(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	hook := &sent{}
	rdb.AddHook(hook)
	pub, err := event.NewWatermillPublisher(rdb, zap.NewNop())
	require.NoError(t, err)
	ordinary, cancel := context.WithTimeout(t.Context(), time.Hour)
	cancel()
	waited, stop := context.WithTimeout(answerby.With(t.Context()), time.Hour)
	defer stop()

	for _, ctx := range []context.Context{ordinary, waited} {
		require.NoError(t, pub.Publish(ctx, &model.Event{EventID: "e", EventType: "task.updated"}))
	}

	assert.Equal(t, []bool{false, true}, hook.limited)
	assert.Equal(t, []bool{false, false}, hook.ended)
}
