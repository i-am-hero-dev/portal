package redisalarm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/redisalarm"
	"iamhero.dev/pkg/redismem/mocks"
)

func TestCheck(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	c := mocks.NewClient(t)
	answer := func(info string, err error) {
		cmd := redis.NewStringCmd(context.Background())
		cmd.SetVal(info)
		cmd.SetErr(err)
		c.EXPECT().Info(mock.Anything, "memory").Return(cmd).Once()
		redisalarm.Check(t.Context(), c, zap.New(core))
	}

	// One error for each check while it lasts, with both numbers.
	for range 2 {
		answer("used_memory:900\r\nmaxmemory:1000\r\n", nil)
		got := logs.TakeAll()
		assert.Len(t, got, 1)
		assert.Equal(t, zapcore.ErrorLevel, got[0].Level)
		assert.Equal(t, map[string]any{"used_memory": int64(900), "maxmemory": int64(1000)}, got[0].ContextMap())
	}
	for _, quiet := range []string{"used_memory:800\r\nmaxmemory:1000\r\n", "used_memory:900\r\nmaxmemory:0\r\n"} {
		answer(quiet, nil)
		assert.Empty(t, logs.TakeAll(), quiet)
	}
	answer("", errors.New("NOPERM"))
	got := logs.TakeAll()
	assert.Len(t, got, 1)
	assert.Equal(t, zapcore.WarnLevel, got[0].Level)
}
